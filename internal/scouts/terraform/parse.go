package terraform

import (
	"encoding/json"
	"fmt"

	tfjson "github.com/hashicorp/terraform-json"
)

// Document kinds, used in the fact source and the tf.source fact.
const (
	kindState = "state"
	kindPlan  = "plan"
)

// resource is one managed resource from a state or plan document.
type resource struct {
	Address string
	Type    string
	Name    string
	Module  string         // absolute module address, "" for the root module
	Values  map[string]any // attribute values (planned values for a plan)
	Unknown map[string]any // plans only: attributes unknown until apply
	Actions []string       // plans only: the change actions
}

// document is a parsed `terraform show -json` state or plan.
type document struct {
	kind      string
	resources []resource
	// refs maps absolute resource address to the absolute references found in
	// its configuration expressions (plans only). It lets a joined resource
	// (a bucket versioning) find its bucket when the bucket name is unknown
	// until apply.
	refs map[string][]string
}

// parse decodes a state or plan document. A document with planned_values is
// a plan; anything else must be a state.
func parse(data []byte) (*document, error) {
	var peek struct {
		Planned json.RawMessage `json:"planned_values"`
	}
	if err := json.Unmarshal(data, &peek); err != nil {
		return nil, fmt.Errorf("terraform: invalid document: %w", err)
	}
	if peek.Planned != nil {
		return parsePlan(data)
	}
	return parseState(data)
}

func parseState(data []byte) (*document, error) {
	var s tfjson.State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("terraform: invalid state: %w", err)
	}
	d := &document{kind: kindState}
	if s.Values != nil {
		d.addModule(s.Values.RootModule, nil)
	}
	return d, nil
}

func parsePlan(data []byte) (*document, error) {
	var p tfjson.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("terraform: invalid plan: %w", err)
	}
	changes := map[string]*tfjson.Change{}
	for _, rc := range p.ResourceChanges {
		changes[rc.Address] = rc.Change
	}
	d := &document{kind: kindPlan, refs: map[string][]string{}}
	d.addModule(p.PlannedValues.RootModule, changes)
	if p.Config != nil {
		d.addConfig(p.Config.RootModule, "")
	}
	return d, nil
}

// addModule walks m and its children, appending managed resources.
func (d *document) addModule(m *tfjson.StateModule, changes map[string]*tfjson.Change) {
	if m == nil {
		return
	}
	for _, r := range m.Resources {
		if r.Mode != tfjson.ManagedResourceMode {
			continue
		}
		res := resource{Address: r.Address, Type: r.Type, Name: r.Name, Module: m.Address, Values: r.AttributeValues}
		if c := changes[r.Address]; c != nil {
			for _, a := range c.Actions {
				res.Actions = append(res.Actions, string(a))
			}
			res.Unknown, _ = c.AfterUnknown.(map[string]any)
		}
		d.resources = append(d.resources, res)
	}
	for _, c := range m.ChildModules {
		d.addModule(c, changes)
	}
}

// addConfig records the references of every resource in the configuration
// tree, made absolute with the module prefix.
func (d *document) addConfig(m *tfjson.ConfigModule, prefix string) {
	if m == nil {
		return
	}
	for _, r := range m.Resources {
		var refs []string
		for _, name := range sortedKeys(r.Expressions) {
			if e := r.Expressions[name]; e != nil {
				for _, ref := range e.References {
					refs = append(refs, prefix+ref)
				}
			}
		}
		if len(refs) > 0 {
			d.refs[prefix+r.Address] = refs
		}
	}
	for _, name := range sortedKeys(m.ModuleCalls) {
		d.addConfig(m.ModuleCalls[name].Module, prefix+"module."+name+".")
	}
}
