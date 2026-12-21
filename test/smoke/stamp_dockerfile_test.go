package smoke

import (
	"strings"
	"testing"

	"github.com/dmallubhotla/hanko/internal/testrepo"
)

const dockerfile = `FROM alpine:3.20
# OCI labels are stamped by hanko at build time
LABEL org.opencontainers.image.title="demo" \
      org.opencontainers.image.version="0.0.0" \
      org.opencontainers.image.revision=unset \
      org.opencontainers.image.created=unset
CMD ["true"]
`

const dockerfileTarget = `stamp-targets:
  - path: Dockerfile
    format: dockerfile-labels
    labels:
      title: demo app
`

func TestStamp_dockerfileLabels(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).
		WriteFile("Dockerfile", dockerfile).
		WriteFile(".hanko.yaml", dockerfileTarget).
		CommitAll("one").Tag("v1.0.0").Commit("two")
	dir := r.Dir()
	sha := git(r, "rev-parse", "HEAD")
	date := git(r, "log", "-1", "--format=%cI", "HEAD")

	t.Run("dry-run diff", func(t *testing.T) {
		out := ok(t, dir, "stamp", "dockerfile-labels", "--dry-run")
		contains(t, "summary", "Dockerfile (dockerfile-labels): version: 0.0.0 → 1.0.1", out)
		contains(t, "diff header", "--- a/Dockerfile\n+++ b/Dockerfile\n@@ -3,4 +3,4 @@", out)
		contains(t, "old version line", `-      org.opencontainers.image.version="0.0.0" \`, out)
		contains(t, "new version line", `+      org.opencontainers.image.version="1.0.1" \`, out)
		contains(t, "new revision line", "+      org.opencontainers.image.revision="+sha+` \`, out)
		eq(t, "did not write", dockerfile, r.ReadFile("Dockerfile"))
	})

	t.Run("apply", func(t *testing.T) {
		ok(t, dir, "stamp", "dockerfile-labels")
		want := strings.NewReplacer(
			`title="demo"`, `title="demo app"`,
			`version="0.0.0"`, `version="1.0.1"`,
			"revision=unset", "revision="+sha,
			"created=unset", "created="+date,
		).Replace(dockerfile)
		eq(t, "labels rewritten in place, comments and layout kept", want, r.ReadFile("Dockerfile"))
	})
}

func TestStamp_dockerfileLabelsMissingLabel(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).
		WriteFile("Dockerfile", "FROM alpine\nLABEL org.opencontainers.image.version=0.0.0\n").
		WriteFile(".hanko.yaml", "stamp-targets:\n  - path: Dockerfile\n    format: dockerfile-labels\n").
		CommitAll("one")
	out := fails(t, r.Dir(), "stamp")
	contains(t, "names the missing label", "org.opencontainers.image.revision", out)
	contains(t, "names the file", "Dockerfile", out)
}

// Seal skips dockerfile-labels: the release commit can't carry its own SHA.
func TestSeal_skipsDockerfileLabels(t *testing.T) {
	t.Parallel()
	r := testrepo.New(t).
		WriteFile("Dockerfile", dockerfile).
		WriteFile("VERSION", "0.0.0\n").
		WriteFile(".hanko.yaml", noPush+dockerfileTarget+"  - path: VERSION\n    format: plain\n").
		CommitAll("one").Tag("v1.0.0").Commit("two")
	dir := r.Dir()

	contains(t, "dry-run marks it skipped", "Dockerfile (dockerfile-labels) — skipped, build-time target", ok(t, dir, "seal", "--dry-run"))
	contains(t, "seal says why", "skipped; build-time target", hanko(t, dir, "seal").combined)
	eq(t, "seal tagged", "v1.0.1", git(r, "tag", "-l", "v1.0.1"))
	eq(t, "VERSION stamped", "1.0.1", trim(r.ReadFile("VERSION")))
	eq(t, "Dockerfile untouched", dockerfile, r.ReadFile("Dockerfile"))
}
