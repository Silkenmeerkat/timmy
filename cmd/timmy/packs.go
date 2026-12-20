package main

// Registration file: each work package adds exactly one blank import here so
// its scouts, checks, renderers and commands register themselves via init().
// Keep the list sorted.

import (
	_ "github.com/Silkenmeerkat/timmy/internal/brain/router"
	_ "github.com/Silkenmeerkat/timmy/internal/checks/aws"
	_ "github.com/Silkenmeerkat/timmy/internal/checks/engine"
	_ "github.com/Silkenmeerkat/timmy/internal/checks/k8s"
	_ "github.com/Silkenmeerkat/timmy/internal/experiments/draft"
	_ "github.com/Silkenmeerkat/timmy/internal/integrations/githubaction"
	_ "github.com/Silkenmeerkat/timmy/internal/integrations/slack"
	_ "github.com/Silkenmeerkat/timmy/internal/render/formats"
	_ "github.com/Silkenmeerkat/timmy/internal/scan"
	_ "github.com/Silkenmeerkat/timmy/internal/scouts/aws"
	_ "github.com/Silkenmeerkat/timmy/internal/scouts/k8s"
	_ "github.com/Silkenmeerkat/timmy/internal/scouts/terraform"
	_ "github.com/Silkenmeerkat/timmy/internal/skills"
	_ "github.com/Silkenmeerkat/timmy/internal/skills/builtin"
)
