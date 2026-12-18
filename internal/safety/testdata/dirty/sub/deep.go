package sub

type client struct{}

func (client) PatchNamespace() {}

func use(c client) { c.PatchNamespace() }
