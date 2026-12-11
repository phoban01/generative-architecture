package main

import (
	"os"

	"github.com/phoban01/generative-architecture/pkg/project"
)

// moduleProxy is the GOPROXY the user ran arch with, kept before a pinned
// project turns the go command offline: the scratch module of a replay
// adapter fetches through it what the module cache lacks (ADR-0016).
var moduleProxy = os.Getenv("GOPROXY")

// loadProject loads the project document. A project that pins its module
// to a version in the module cache (ADR-0014) is read with the go command
// kept offline: nothing is fetched (EXT-5), and a module missing from the
// cache fails with the go mod download command that fetches it. The module
// cache is outside any workspace, so GOWORK is off too.
func loadProject(g globals) (project.Project, error) {
	p, err := project.Load(g.project)
	if err != nil {
		return p, err
	}
	if p.Pinned() {
		for name, value := range map[string]string{"GOPROXY": "off", "GOWORK": "off", "GOFLAGS": "-mod=readonly"} {
			if err := os.Setenv(name, value); err != nil {
				return p, err
			}
		}
	}
	return p, nil
}
