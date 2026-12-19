package aws

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"

	"github.com/Silkenmeerkat/timmy/internal/config"
)

type fakeACM struct {
	pages   [][]acmtypes.CertificateSummary
	certs   map[string]acmtypes.CertificateDetail
	errList error
	errDesc map[string]error
}

func (f *fakeACM) ListCertificates(_ context.Context, in *acm.ListCertificatesInput, _ ...func(*acm.Options)) (*acm.ListCertificatesOutput, error) {
	i := page(in.NextToken)
	return &acm.ListCertificatesOutput{CertificateSummaryList: at(f.pages, i), NextToken: next(i, len(f.pages))}, f.errList
}

func (f *fakeACM) DescribeCertificate(_ context.Context, in *acm.DescribeCertificateInput, _ ...func(*acm.Options)) (*acm.DescribeCertificateOutput, error) {
	if err := f.errDesc[*in.CertificateArn]; err != nil {
		return nil, err
	}
	c := f.certs[*in.CertificateArn]
	return &acm.DescribeCertificateOutput{Certificate: &c}, nil
}

func TestACMCertificateExpiry(t *testing.T) {
	soon := testNow.Add(10*24*time.Hour + 5*time.Hour)
	expired := testNow.Add(-36 * time.Hour)
	api := &fakeACM{
		pages: [][]acmtypes.CertificateSummary{{{CertificateArn: awssdk.String("arn:soon")}}, {{CertificateArn: awssdk.String("arn:expired")}, {CertificateArn: awssdk.String("arn:pending")}}},
		certs: map[string]acmtypes.CertificateDetail{
			"arn:soon":    {NotAfter: &soon, Status: acmtypes.CertificateStatusIssued},
			"arn:expired": {NotAfter: &expired, Status: acmtypes.CertificateStatusExpired},
			"arn:pending": {Status: acmtypes.CertificateStatusPendingValidation},
		},
	}
	h := newHarness(config.Default())
	if err := collectACM(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	k := "acm.certificate|"
	h.assertFacts(t, map[string]any{
		k + "arn:soon|not_after": rfc3339(soon), k + "arn:soon|status": "ISSUED", k + "arn:soon|expires_in_days": float64(10),
		k + "arn:expired|not_after": rfc3339(expired), k + "arn:expired|status": "EXPIRED", k + "arn:expired|expires_in_days": float64(-2),
		k + "arn:pending|not_after": nil, k + "arn:pending|status": "PENDING_VALIDATION", k + "arn:pending|expires_in_days": nil,
	})
}

func TestACMDeniedAndErrors(t *testing.T) {
	h := newHarness(config.Default())
	if err := collectACM(context.Background(), &fakeACM{errList: accessDenied("AccessDeniedException")}, h.e); err != nil || len(h.gaps()) != 1 {
		t.Errorf("denied list: %v %v", err, h.gaps())
	}
	pages := [][]acmtypes.CertificateSummary{{{CertificateArn: awssdk.String("arn:a")}, {CertificateArn: awssdk.String("arn:b")}}}
	certs := map[string]acmtypes.CertificateDetail{"arn:b": {Status: acmtypes.CertificateStatusIssued}}
	h = newHarness(config.Default())
	api := &fakeACM{pages: pages, certs: certs, errDesc: map[string]error{"arn:a": accessDenied("AccessDeniedException")}}
	if err := collectACM(context.Background(), api, h.e); err != nil || len(h.gaps()) != 1 || h.gaps()[0]["operation"] != "DescribeCertificate" {
		t.Errorf("denied describe: %v %v", err, h.gaps())
	}
	if _, ok := h.values()["acm.certificate|arn:b|status"]; !ok {
		t.Error("later certificates must still be collected after a denied describe")
	}
	boom := errors.New("boom")
	if err := collectACM(context.Background(), &fakeACM{errList: boom}, h.e); !errors.Is(err, boom) {
		t.Errorf("list: %v", err)
	}
	api = &fakeACM{pages: pages, errDesc: map[string]error{"arn:a": boom}}
	if err := collectACM(context.Background(), api, h.e); !errors.Is(err, boom) {
		t.Errorf("describe: %v", err)
	}
}

type fakeR53 struct {
	zones   [][]r53types.HostedZone
	records map[string][][]r53types.ResourceRecordSet // zone id -> pages
	errZone error
	errRec  error
	inputs  []*route53.ListResourceRecordSetsInput
}

func (f *fakeR53) ListHostedZones(_ context.Context, in *route53.ListHostedZonesInput, _ ...func(*route53.Options)) (*route53.ListHostedZonesOutput, error) {
	i := page(in.Marker)
	n := next(i, len(f.zones))
	return &route53.ListHostedZonesOutput{HostedZones: at(f.zones, i), NextMarker: n, IsTruncated: n != nil}, f.errZone
}

func (f *fakeR53) ListResourceRecordSets(_ context.Context, in *route53.ListResourceRecordSetsInput, _ ...func(*route53.Options)) (*route53.ListResourceRecordSetsOutput, error) {
	f.inputs = append(f.inputs, in)
	pages := f.records[*in.HostedZoneId]
	i := 0
	if in.StartRecordName != nil {
		i, _ = strconv.Atoi(*in.StartRecordName)
	}
	out := &route53.ListResourceRecordSetsOutput{ResourceRecordSets: at(pages, i)}
	if n := next(i, len(pages)); n != nil {
		out.IsTruncated = true
		out.NextRecordName = n
		out.NextRecordType = r53types.RRTypeA
		out.NextRecordIdentifier = awssdk.String("id-" + *n)
	}
	return out, f.errRec
}

func rec(name string, typ r53types.RRType, hc string) r53types.ResourceRecordSet {
	r := r53types.ResourceRecordSet{Name: awssdk.String(name), Type: typ}
	if hc != "" {
		r.HealthCheckId = awssdk.String(hc)
	}
	return r
}

func TestRoute53Records(t *testing.T) {
	weighted := rec("www.example.com.", r53types.RRTypeA, "")
	weighted.SetIdentifier = awssdk.String("blue")
	weighted.Weight = awssdk.Int64(10)
	api := &fakeR53{
		zones: [][]r53types.HostedZone{{{Id: awssdk.String("/hostedzone/Z1")}}, {{Id: awssdk.String("/hostedzone/Z2")}}},
		records: map[string][][]r53types.ResourceRecordSet{
			"/hostedzone/Z1": {
				{rec("example.com.", r53types.RRTypeNs, ""), rec("api.example.com.", r53types.RRTypeA, "hc-1")},
				{rec("example.com.", r53types.RRTypeSoa, ""), weighted, rec("v6.example.com.", r53types.RRTypeAaaa, ""), rec("c.example.com.", r53types.RRTypeCname, "hc-2"), rec("t.example.com.", r53types.RRTypeTxt, "")},
			},
			"/hostedzone/Z2": {{rec("b.other.org.", r53types.RRTypeA, "")}},
		},
	}
	h := newHarness(config.Default())
	h.e.region = ""
	if err := collectRoute53(context.Background(), api, h.e); err != nil {
		t.Fatal(err)
	}
	p := "route53.record|arn:aws:route53:::hostedzone/"
	h.assertFacts(t, map[string]any{
		p + "Z1/recordset/api.example.com./A|health_check.attached": true, p + "Z1/recordset/api.example.com./A|routing_policy": "simple", p + "Z1/recordset/api.example.com./A|type": "A",
		p + "Z1/recordset/www.example.com./A/blue|health_check.attached": false, p + "Z1/recordset/www.example.com./A/blue|routing_policy": "weighted", p + "Z1/recordset/www.example.com./A/blue|type": "A",
		p + "Z1/recordset/v6.example.com./AAAA|health_check.attached": false, p + "Z1/recordset/v6.example.com./AAAA|routing_policy": "simple", p + "Z1/recordset/v6.example.com./AAAA|type": "AAAA",
		p + "Z1/recordset/c.example.com./CNAME|health_check.attached": true, p + "Z1/recordset/c.example.com./CNAME|routing_policy": "simple", p + "Z1/recordset/c.example.com./CNAME|type": "CNAME",
		p + "Z2/recordset/b.other.org./A|health_check.attached": false, p + "Z2/recordset/b.other.org./A|routing_policy": "simple", p + "Z2/recordset/b.other.org./A|type": "A",
	})
	if len(api.inputs) != 3 || awssdk.ToString(api.inputs[1].StartRecordIdentifier) != "id-1" || api.inputs[1].StartRecordType != r53types.RRTypeA {
		t.Errorf("record pagination must pass the Next* cursor back: %+v", api.inputs)
	}
	if h.facts[0].Resource.Region != "" {
		t.Error("Route 53 is global")
	}
}

func TestRoute53DeniedAndErrors(t *testing.T) {
	denied := accessDenied("AccessDenied")
	zones := [][]r53types.HostedZone{{{Id: awssdk.String("/hostedzone/Z1")}}}
	for name, api := range map[string]*fakeR53{"zones": {errZone: denied}, "records": {zones: zones, errRec: denied}} {
		h := newHarness(config.Default())
		if err := collectRoute53(context.Background(), api, h.e); err != nil || len(h.gaps()) != 1 {
			t.Errorf("%s: %v %v", name, err, h.gaps())
		}
	}
	boom := errors.New("boom")
	for name, api := range map[string]*fakeR53{"zones": {errZone: boom}, "records": {zones: zones, errRec: boom}} {
		if err := collectRoute53(context.Background(), api, newHarness(config.Default()).e); !errors.Is(err, boom) {
			t.Errorf("%s: want boom, got %v", name, err)
		}
	}
}

func TestRoute53RoutingPolicies(t *testing.T) {
	for name, tc := range map[string]struct {
		mod  func(*r53types.ResourceRecordSet)
		want string
	}{
		"simple":                     {func(*r53types.ResourceRecordSet) {}, "simple"},
		"failover":                   {func(r *r53types.ResourceRecordSet) { r.Failover = r53types.ResourceRecordSetFailoverPrimary }, "failover"},
		"weighted":                   {func(r *r53types.ResourceRecordSet) { r.Weight = awssdk.Int64(0) }, "weighted"},
		"latency":                    {func(r *r53types.ResourceRecordSet) { r.Region = r53types.ResourceRecordSetRegionEuWest1 }, "latency"},
		"geolocation":                {func(r *r53types.ResourceRecordSet) { r.GeoLocation = &r53types.GeoLocation{} }, "geolocation"},
		"geoproximity":               {func(r *r53types.ResourceRecordSet) { r.GeoProximityLocation = &r53types.GeoProximityLocation{} }, "geoproximity"},
		"ip-based":                   {func(r *r53types.ResourceRecordSet) { r.CidrRoutingConfig = &r53types.CidrRoutingConfig{} }, "ip-based"},
		"multivalue":                 {func(r *r53types.ResourceRecordSet) { r.MultiValueAnswer = awssdk.Bool(true) }, "multivalue"},
		"multivalue false is simple": {func(r *r53types.ResourceRecordSet) { r.MultiValueAnswer = awssdk.Bool(false) }, "simple"},
	} {
		t.Run(name, func(t *testing.T) {
			r := rec("x.example.com.", r53types.RRTypeA, "")
			tc.mod(&r)
			api := &fakeR53{
				zones:   [][]r53types.HostedZone{{{Id: awssdk.String("/hostedzone/Z1")}}},
				records: map[string][][]r53types.ResourceRecordSet{"/hostedzone/Z1": {{r}}},
			}
			h := newHarness(config.Default())
			if err := collectRoute53(context.Background(), api, h.e); err != nil {
				t.Fatal(err)
			}
			got, ok := h.values()["route53.record|arn:aws:route53:::hostedzone/Z1/recordset/x.example.com./A|routing_policy"]
			if !ok || got != tc.want {
				t.Errorf("routing_policy = %v (present %v), want %q", got, ok, tc.want)
			}
		})
	}
}
