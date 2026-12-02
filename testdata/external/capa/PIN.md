# Pinned upstream: Cluster API Provider AWS

Checkpoint D (ADR-0014) runs the extractor on a production-size provider
that was not written for it. This directory holds the project documents for
it. It holds no upstream source.

## Source

- Module: `sigs.k8s.io/cluster-api-provider-aws/v2`
- Version: `v2.13.1` (tag `v2.13.1`, commit
  `6883178c3a1f426ecf70bc7dcf3ed0f4189e21a6`, 2026-09-30)
- Zip hash: `h1:/IgIR9/m9rYj7CSTBWMm2Kn3EIKOpwK06GheYvhMFEc=`
- Licence: Apache-2.0, unchanged in the module.
- controller-runtime v0.23.3, the version this repository pins; Cluster API
  v1.13.4.

## How the pin works

`project.yaml` names the module and `version: v2.13.1`. `arch` reads the
module from the Go module cache at that version and never fetches: a
missing module fails with the `go mod download` command. The go command
verifies the cache against `go.sum`, so the zip hash above identifies every
file. `TestExternalCAPAPinned` checks that the cache holds that hash.

The catalog names the provider's CRDs and Cluster API's `Cluster` and
`Machine` CRDs inside their modules, as `<module>@<version>/<path>`.
Nothing is copied.

Fill the cache once, then run offline:

    go mod download sigs.k8s.io/cluster-api-provider-aws/v2@v2.13.1
    cd "$(go env GOMODCACHE)/sigs.k8s.io/cluster-api-provider-aws/v2@v2.13.1" && go mod download

The CI `go` job runs both commands before the tests. The second fills the
module's own dependencies; the module's `go.sum` is complete, so the go
command writes nothing into the read-only cache.

## Why this project

- It is a real infrastructure provider with nineteen reconcilers, so it
  tests the extractor at production size.
- It is on both sides of the Cluster API contract: it reads `Cluster` and
  `Machine`, and other controllers read its `AWSCluster` and `AWSMachine`.
- Its AWS calls sit behind service interfaces, the shape ARCH-13 external
  effects need.
- Its controller-runtime version is the one this repository pins, so no
  module file changes.

## What is selected

`spec.packages` selects `./controllers`: `AWSCluster`, `AWSMachine`,
`AWSMachineTemplate`, `AWSManagedCluster` and `ROSACluster`. Checkpoint D
models `AWSManagedCluster`, `AWSCluster` and `AWSMachine`; the other two
stay in the support report.

## Files

- `project.yaml` and `constraints.yaml` are hand-written; `arch init` has
  no `--version` flag yet.
- `cluster.yaml`, `cluster-abstraction.yaml` and `cluster-externals.yaml` model
  the `AWSCluster` reconciler alone; `TestExternalCAPACluster` extracts,
  generates and checks it.
- `system.yaml`, `system-abstraction.yaml` and the two boundaries under
  `boundaries/` (Cluster API core, EKS control plane) compose both modelled
  reconcilers over one Cluster; `TestExternalCAPASystem` extracts, generates
  and checks the composed model.
- `managed.yaml` and `managed-abstraction.yaml` model the `AWSManagedCluster`
  reconciler alone (`spec.reconcilers`); `TestExternalCAPAManagedCluster`
  extracts, generates and checks it.
- `generated/support.yaml` is the output of `arch extract`. A test in
  `cmd/arch` keeps it current.
- `FOLLOWUPS.md` lists the gaps the support report shows, grouped as in
  ADR-0014, and their state.
