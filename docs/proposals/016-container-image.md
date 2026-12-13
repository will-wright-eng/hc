---
type: design
status: in-progress
created: 2026-12-01
---

# 016 — Container Image on ghcr

## Context

`hc` ships as GitHub release tarballs, a Homebrew tap, and `go install`. None of
those fit a consumer that builds its own Docker image: the only option is a
hand-written `curl … | tar` step against a release URL. Dependabot's docker
ecosystem and Renovate can't see that step, so `hc` becomes the one dependency
in the consumer's Dockerfile that gets bumped by hand.
[011](011-repo-best-practices-audit.md) Tier 2 item 3 flagged the missing image.
The concrete ask from a downstream consumer was to publish
`ghcr.io/will-wright-eng/hc` so it can be used as a `COPY --from` stage like the
consumer's other tools.

## Decision

Publish a multi-arch image to `ghcr.io/will-wright-eng/hc` from the existing
goreleaser release, using `dockers_v2`.

### Image contents

```dockerfile
FROM alpine:3.24@sha256:…
RUN apk add --no-cache git && git config --system --add safe.directory '*'
COPY $TARGETPLATFORM/hc /usr/local/bin/hc
WORKDIR /repo
ENTRYPOINT ["hc"]
```

- **Alpine + git, not scratch.** `hc` runs the `git` binary
  (`internal/git/`), so a scratch image would only work as a `COPY --from`
  source. Alpine supports both uses, `docker run -v "$PWD:/repo"` and
  `COPY --from`, for about 14 MB of extra layer (about 28 MB uncompressed in
  total).
- **`safe.directory '*'` in system config.** A bind-mounted repo is almost
  always owned by a different uid than the container user, and git refuses it
  with "detected dubious ownership". This was verified locally: running as uid
  1234 with `GIT_CONFIG_NOSYSTEM=1` fails, and with the image's config it
  succeeds. The wildcard is acceptable because the container exists to read
  whatever repo is mounted into it.
- **Binary at `/usr/local/bin/hc`**, a stable path for
  `COPY --from=ghcr.io/will-wright-eng/hc:X.Y.Z /usr/local/bin/hc /usr/local/bin/hc`.
  The binary is the same `CGO_ENABLED=0` build as the tarballs, so it runs on
  any base image that has git.
- **Base pinned by digest**, matching the repo's SHA-pinned actions. A new
  `docker` Dependabot ecosystem keeps the tag and digest current.
- Runs as root by default. Output goes to stdout, so
  `docker run … > hotspots.json` writes host-owned files. Callers that write
  inside the mount can pass `--user`.

### Tags and metadata

- `X.Y.Z`, `X.Y`, `X`, `latest` on `linux/amd64` and `linux/arm64`. The exact
  tag is what Dependabot and Renovate track. The floating tags are for
  consumers who don't pin.
- OCI labels on the image config: title, description, source, version,
  revision, created, licenses. The description, source, and licenses are
  repeated as `index:` annotations because ghcr reads a multi-arch package's
  description from the index.
- Supply chain stays at buildx defaults: goreleaser's SBOM attestation plus
  buildx's default provenance. GitHub artifact attestations and cosign are
  deferred (see [Follow-up](#follow-up)).

### Pipeline

- `.goreleaser.yaml` → `dockers_v2`. Images build and push in goreleaser's
  publish phase, before it publishes the release-please draft. A failed push
  therefore leaves the draft unpublished.
- `release.yml` → the goreleaser job gains `packages: write`, QEMU (the arm64
  `RUN apk add` runs emulated on the amd64 runner), buildx, and a ghcr login
  using `GITHUB_TOKEN`. Permissions moved from workflow level to job level
  ([011](011-repo-best-practices-audit.md) Tier 2 item 4). goreleaser is pinned
  to `~> v2` because `dockers_v2` becomes `dockers` in v3.
- `release-check.yml` (new) → runs on PRs touching the Dockerfile, goreleaser
  config, `go.mod`, or the release workflows. It runs `goreleaser check` and a
  snapshot release, which loads `latest-amd64` and `latest-arm64` into the
  daemon without pushing. It then runs each image's `--version` and an analyze
  against the checkout. The checkout is owned by the runner user, so the
  analyze also exercises `safe.directory`. This covers
  [011](011-repo-best-practices-audit.md) Tier 1 item 5 for the release path.
- `release-please-config.json` → `extra-files: [readme.md]`. release-please
  rewrites the readme's pinned `COPY --from` tag between
  `x-release-please-start-version` markers on each release.

## Alternatives considered

- **`ko`.** It builds Go images without a Dockerfile, but its default base is
  distroless with no git, so the image could not run on its own.
- **scratch plus a separate `-git` variant.** It would double the tags and
  Dockerfiles for a size saving that `COPY --from` consumers don't care about,
  since they only take the binary.
- **Native arm64 runner instead of QEMU.** goreleaser builds every platform in
  one job, and the only emulated step is `apk add`, which takes seconds.

## Consequences

- Consumers can write `COPY --from=ghcr.io/will-wright-eng/hc:X.Y.Z …` (or pin
  a digest), and their dependency bots manage it.
- The release job gains a failure mode (registry push). A rerun after a failed
  push currently fails at the "Create and push release tag" step because the
  tag already exists. Recovery is to delete the tag, or to make that step
  idempotent.
- The base image becomes a dependency that needs patching. Dependabot opens
  PRs, and an image rebuild needs a release.

## Follow-up

- **One-time, after the first release:** a ghcr package pushed from Actions is
  private by default. Set it to public under the package settings and confirm
  it is linked to the repo. Then flip this doc to `shipped`.
- GitHub artifact attestations (`actions/attest-build-provenance`) on the image
  digest and the tarballs ([011](011-repo-best-practices-audit.md) Tier 2
  item 2).
- Make the release tag step idempotent so a failed publish can be rerun.

## References

- [GoReleaser `dockers_v2`](https://goreleaser.com/customization/dockers_v2/)
- [Working with the Container registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry), including connecting a package to a repository and multi-arch descriptions
- [git `safe.directory`](https://git-scm.com/docs/git-config#Documentation/git-config.txt-safedirectory)
- [release-please generic updater (`extra-files`)](https://github.com/googleapis/release-please/blob/main/docs/customizing.md#updating-arbitrary-files)
- [011-repo-best-practices-audit.md](011-repo-best-practices-audit.md): Tier 1 item 5, Tier 2 items 2–4
