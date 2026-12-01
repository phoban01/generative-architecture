package main

import (
	"os"

	"github.com/phoban01/generative-architecture/pkg/project"
)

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
