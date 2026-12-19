package aws

import (
	"context"
	"math"
	"strings"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
)

// acmAPI is the read-only slice of ACM the scout uses.
type acmAPI interface {
	ListCertificates(ctx context.Context, in *acm.ListCertificatesInput, opts ...func(*acm.Options)) (*acm.ListCertificatesOutput, error)
	DescribeCertificate(ctx context.Context, in *acm.DescribeCertificateInput, opts ...func(*acm.Options)) (*acm.DescribeCertificateOutput, error)
}

// route53API is the read-only slice of Route 53 the scout uses.
type route53API interface {
	ListHostedZones(ctx context.Context, in *route53.ListHostedZonesInput, opts ...func(*route53.Options)) (*route53.ListHostedZonesOutput, error)
	ListResourceRecordSets(ctx context.Context, in *route53.ListResourceRecordSetsInput, opts ...func(*route53.Options)) (*route53.ListResourceRecordSetsOutput, error)
}

func collectACM(ctx context.Context, api acmAPI, e *emitter) error {
	p := acm.NewListCertificatesPaginator(api, &acm.ListCertificatesInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("acm", "ListCertificates", err)
		}
		for _, s := range out.CertificateSummaryList {
			d, err := api.DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: s.CertificateArn})
			if err != nil {
				if err := e.fail("acm", "DescribeCertificate", err); err != nil {
					return err
				}
				continue
			}
			c := d.Certificate
			r := e.ref("acm.certificate", awssdk.ToString(s.CertificateArn), nil)
			var notAfter, days any
			if c.NotAfter != nil {
				notAfter = rfc3339(*c.NotAfter)
				days = int(math.Floor(c.NotAfter.Sub(e.clock.Now()).Hours() / 24))
			}
			const src = "aws:acm:DescribeCertificate"
			e.fact(r, "not_after", notAfter, src)
			e.fact(r, "status", string(c.Status), src)
			e.fact(r, "expires_in_days", days, src)
		}
	}
	return nil
}

// recordTypes are the record types that carry user traffic and so can have
// health checks; NS, SOA, TXT and the like are skipped.
var recordTypes = []r53types.RRType{r53types.RRTypeA, r53types.RRTypeAaaa, r53types.RRTypeCname}

func collectRoute53(ctx context.Context, api route53API, e *emitter) error {
	p := route53.NewListHostedZonesPaginator(api, &route53.ListHostedZonesInput{})
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return e.fail("route53", "ListHostedZones", err)
		}
		for _, z := range out.HostedZones {
			if err := route53Zone(ctx, api, e, z.Id); err != nil {
				return err
			}
		}
	}
	return nil
}

func route53Zone(ctx context.Context, api route53API, e *emitter, zoneID *string) error {
	zone := strings.TrimPrefix(awssdk.ToString(zoneID), "/hostedzone/")
	in := &route53.ListResourceRecordSetsInput{HostedZoneId: zoneID}
	for {
		out, err := api.ListResourceRecordSets(ctx, in)
		if err != nil {
			return e.fail("route53", "ListResourceRecordSets", err)
		}
		for _, rr := range out.ResourceRecordSets {
			emitRecord(e, zone, rr)
		}
		if !out.IsTruncated {
			return nil
		}
		in.StartRecordName, in.StartRecordType, in.StartRecordIdentifier = out.NextRecordName, out.NextRecordType, out.NextRecordIdentifier
	}
}

func emitRecord(e *emitter, zone string, rr r53types.ResourceRecordSet) {
	if !contains(recordTypes, rr.Type) {
		return
	}
	id := "arn:aws:route53:::hostedzone/" + zone + "/recordset/" + awssdk.ToString(rr.Name) + "/" + string(rr.Type)
	if rr.SetIdentifier != nil {
		id += "/" + *rr.SetIdentifier
	}
	r := e.ref("route53.record", id, nil)
	e.fact(r, "health_check.attached", rr.HealthCheckId != nil, "aws:route53:ListResourceRecordSets")
	e.fact(r, "type", string(rr.Type), "aws:route53:ListResourceRecordSets")
	e.fact(r, "routing_policy", routingPolicy(rr), "aws:route53:ListResourceRecordSets")
}

// routingPolicy names how Route 53 chooses between records of one name.
func routingPolicy(rr r53types.ResourceRecordSet) string {
	if rr.Failover != "" {
		return "failover"
	}
	if rr.Weight != nil {
		return "weighted"
	}
	if rr.Region != "" {
		return "latency"
	}
	if rr.GeoLocation != nil {
		return "geolocation"
	}
	if rr.GeoProximityLocation != nil {
		return "geoproximity"
	}
	if rr.CidrRoutingConfig != nil {
		return "ip-based"
	}
	if awssdk.ToBool(rr.MultiValueAnswer) {
		return "multivalue"
	}
	return "simple"
}

func contains[T comparable](s []T, v T) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
