# Development Guide for kubectl-cost

## Building

Only a Go toolchain is needed. Use the latest patch release of Go so that the
binary includes the latest standard library security fixes.

Build:

``` sh
make build
```

The information printed by `kubectl cost version` (version, commit, tree state,
commit date) is embedded by the Go toolchain from git, so build from a git
checkout.

Install:

If your `GOPATH` is default and you have `/home/USERNAME/go/bin` in your path, you can use `make install`. Otherwise:

``` sh
chmod +x cmd/kubectl-cost/kubectl-cost
cp cmd/kubectl-cost/kubectl-cost /somewhere/in/your/PATH/kubectl-cost
```

As long as the binary is still named `kubectl-cost` and is somewhere in your `PATH`, it will be usable.

## Testing

``` sh
make vet
make test
make vulncheck
```

`make vulncheck` runs [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck)
at the version pinned in the Makefile.

### Integration test

`test/integration.sh` runs the usage examples against the cluster of your
current kube context. It expects Kubecost in the `kubecost` namespace with the
release name `kubecost`. Extra arguments are passed to every command.

``` sh
make build

# Kubecost v3
test/integration.sh ./cmd/kubectl-cost/kubectl-cost

# Kubecost v2 or earlier
test/integration.sh ./cmd/kubectl-cost/kubectl-cost --use-v2

# A different kube context
test/integration.sh ./cmd/kubectl-cost/kubectl-cost --context my-cluster
```

The commands run concurrently. The script prints the output of each one and
lists any that failed.

## Dependency policy

- Keep dependencies few. Prefer the standard library over adding a module.
- `govulncheck` runs on every pull request, before every release, and weekly.
- Dependabot opens grouped updates weekly: Kubernetes modules together, other Go
  minor and patch updates together, and GitHub Actions together. Security
  updates are grouped separately.
- CI and releases build with the latest stable Go patch release.
- GitHub Actions are pinned to full commit SHAs, and build tools are pinned to
  versions in the Makefile.

## Releasing

Tag from `main` with a valid SemVer version (e.g. `v0.7.0`) that is after the most recent release. For writing release notes, you can use `git log` to see commits since the last release (e.g. `git log v0.6.7..HEAD`); drafts live in [docs/release-notes](docs/release-notes). There is a [GitHub Actions workflow](.github/workflows/build-release.yaml) that is triggered by any pushed tag prefixed with `v`. It runs the tests and vulnerability scan, then runs `make release` and publishes a GitHub release containing:

- the binaries and `.tar.gz` archives for each platform
- `kubectl-cost-checksums.txt`, the SHA-256 checksums of the archives
- `kubectl-cost-sbom.cdx.json`, a CycloneDX SBOM

Releases below 1.0 are betas. Do not mark them as GitHub pre-releases, because Krew only gets regular releases.

Once the release completes, publish it to [krew](https://github.com/kubernetes-sigs/krew-index/blob/master/plugins/cost.yaml). The workflow run's summary shows the command, or run this from the repo:

```sh
./scripts/krew-release.sh v0.7.0
```

It fills in [`.krew.yaml`](.krew.yaml) from the release's tag and opens the krew-index PR as you, using your `gh` login. Add `--dry-run` before the tag to only print the manifest. Make sure the PR gets merged.
