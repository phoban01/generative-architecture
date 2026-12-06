//go:build archreplay

// Package hack keeps the module requirement the generated replay adapter
// needs. arch replay builds the adapter inside this module with a build
// overlay, so its imports must resolve here; the blank imports below make
// go mod tidy keep the requirement and its sums. The build tag keeps the
// file out of every ordinary build.
package hack

import (
	_ "github.com/phoban01/generative-architecture/pkg/conformance"
	_ "github.com/phoban01/generative-architecture/pkg/controllerruntime"
	_ "github.com/phoban01/generative-architecture/pkg/effect"
	_ "github.com/phoban01/generative-architecture/pkg/krm"
	_ "github.com/phoban01/generative-architecture/pkg/model"
)
