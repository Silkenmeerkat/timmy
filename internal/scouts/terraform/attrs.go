package terraform

import "slices"

// Attribute accessors. They tolerate the shapes terraform show -json emits:
// absent and null attributes read as the zero value, and attributes that are
// unknown until apply are reported by unk.

// unk reports whether attr is unknown until apply. A nil resource (a joined
// resource that does not exist) has no unknowns.
func (r *resource) unk(attr string) bool {
	return r != nil && r.Unknown[attr] == true
}

// unkAny reports whether attr, or any element of it, is unknown until apply.
func (r *resource) unkAny(attr string) bool {
	switch v := r.Unknown[attr].(type) {
	case bool:
		return v
	case []any:
		return slices.Contains(v, any(true))
	}
	return false
}

// str returns attr as a string, or "".
func (r *resource) str(attr string) string {
	s, _ := r.Values[attr].(string)
	return s
}

// boolean returns attr as a bool, false when absent.
func (r *resource) boolean(attr string) bool {
	if r == nil {
		return false
	}
	v, _ := r.Values[attr].(bool)
	return v
}

// num returns attr as a number and whether it is present.
func (r *resource) num(attr string) (float64, bool) {
	v, ok := r.Values[attr].(float64)
	return v, ok
}

// list returns attr as a list, or nil.
func (r *resource) list(attr string) []any {
	if r == nil {
		return nil
	}
	l, _ := r.Values[attr].([]any)
	return l
}

// firstBlock returns the first element of a block list as an object.
func (r *resource) firstBlock(attr string) map[string]any {
	if l := r.list(attr); len(l) > 0 {
		m, _ := l[0].(map[string]any)
		return m
	}
	return nil
}

// tags returns the resource's tags (tags_all when known, else tags), keeping
// only string values; nil when there are none.
func (r *resource) tags() map[string]string {
	src, _ := r.Values["tags_all"].(map[string]any)
	if src == nil {
		src, _ = r.Values["tags"].(map[string]any)
	}
	var out map[string]string
	for k, v := range src {
		if s, ok := v.(string); ok {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = s
		}
	}
	return out
}
