package gittag

import (
	"errors"
	"strings"
	"testing"

	"github.com/dmallubhotla/hanko/internal/testrepo"
)

func TestEnsureAtHead_createsAnnotatedTag(t *testing.T) {
	r := testrepo.New(t).Commit("one")
	already, err := EnsureAtHead(r.Dir(), "v1.0.0", "Release v1.0.0", false)
	if err != nil {
		t.Fatal(err)
	}
	if already {
		t.Errorf("alreadyExists = true, want false")
	}

	// Confirm the tag exists and is annotated (has a tag object, not just a ref).
	out := r.Git("cat-file", "-t", "v1.0.0")
	if strings.TrimSpace(out) != "tag" {
		t.Errorf("cat-file -t v1.0.0 = %q, want %q (annotated tag)", strings.TrimSpace(out), "tag")
	}
}

func TestEnsureAtHead_idempotentWhenAlreadyAtHead(t *testing.T) {
	r := testrepo.New(t).Commit("one").Tag("v1.0.0")
	already, err := EnsureAtHead(r.Dir(), "v1.0.0", "msg", false)
	if err != nil {
		t.Fatalf("expected no error on idempotent rerun, got %v", err)
	}
	if !already {
		t.Errorf("alreadyExists = false, want true")
	}
}

func TestEnsureAtHead_conflictWhenTagPointsElsewhere(t *testing.T) {
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").Commit("two")
	_, err := EnsureAtHead(r.Dir(), "v1.0.0", "msg", false)
	if !errors.Is(err, ErrTagConflict) {
		t.Fatalf("want ErrTagConflict, got %v", err)
	}
}

func TestExists_andAtHead(t *testing.T) {
	r := testrepo.New(t).Commit("one").Tag("v1.0.0").Commit("two")

	ok, err := Exists(r.Dir(), "v1.0.0")
	if err != nil || !ok {
		t.Errorf("Exists(v1.0.0) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = Exists(r.Dir(), "v9.9.9")
	if err != nil || ok {
		t.Errorf("Exists(v9.9.9) = (%v, %v), want (false, nil)", ok, err)
	}

	ok, err = AtHead(r.Dir(), "v1.0.0")
	if err != nil || ok {
		t.Errorf("AtHead(v1.0.0) = (%v, %v), want (false, nil) — tag is on parent", ok, err)
	}
}

func TestOnRemote(t *testing.T) {
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("first").Tag("v1.0.0").Tag("v1.0.0-rc.1").Tag("x/v2.0.0")
	r.Git("remote", "add", "origin", bare)
	r.Git("push", "-q", "origin", "refs/tags/v1.0.0", "refs/tags/x/v2.0.0")

	for name, want := range map[string]bool{
		"v1.0.0":      true,
		"v1.0.0-rc.1": false,
		// ls-remote would match refs/tags/x/v2.0.0 on the trailing component.
		"v2.0.0": false,
	} {
		got, err := OnRemote(r.Dir(), "origin", name)
		if err != nil {
			t.Fatalf("OnRemote(%q): %v", name, err)
		}
		if got != want {
			t.Errorf("OnRemote(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestOnRemote_unreachableRemoteIsAnError(t *testing.T) {
	r := testrepo.New(t).Commit("first")
	r.Git("remote", "add", "origin", r.Dir()+"-does-not-exist")
	if _, err := OnRemote(r.Dir(), "origin", "v1.0.0"); err == nil {
		t.Fatal("want an error for an unreachable remote, got nil")
	}
}

// ls-remote on the remote's name would ask the fetch URL, which is not where a push goes.
func TestOnRemote_checksPushURLNotFetchURL(t *testing.T) {
	fetchSide, pushSide := testrepo.NewBare(t), testrepo.NewBare(t)
	r := testrepo.New(t).Commit("first").Tag("v1.0.0")
	r.Git("remote", "add", "origin", fetchSide)
	r.Git("push", "-q", "origin", "refs/tags/v1.0.0")
	r.Git("remote", "set-url", "--push", "origin", pushSide)

	got, err := OnRemote(r.Dir(), "origin", "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Error("OnRemote = true with the tag only on the fetch URL, want false")
	}
}

// A push to several pushurls can land on some and not others.
func TestOnRemote_needsEveryPushURL(t *testing.T) {
	first, second := testrepo.NewBare(t), testrepo.NewBare(t)
	r := testrepo.New(t).Commit("first").Tag("v1.0.0")
	r.Git("remote", "add", "origin", first)
	r.Git("push", "-q", "origin", "refs/tags/v1.0.0")
	r.Git("remote", "set-url", "--add", "--push", "origin", first)
	r.Git("remote", "set-url", "--add", "--push", "origin", second)

	got, err := OnRemote(r.Dir(), "origin", "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Error("OnRemote = true with the tag on one of two push URLs, want false")
	}

	r.Git("push", "-q", "origin", "refs/tags/v1.0.0")
	if got, err = OnRemote(r.Dir(), "origin", "v1.0.0"); err != nil || !got {
		t.Errorf("OnRemote = %v, %v once both push URLs have the tag, want true, nil", got, err)
	}
}

func TestOnRemote_acceptsPathAsRemote(t *testing.T) {
	bare := testrepo.NewBare(t)
	r := testrepo.New(t).Commit("first").Tag("v1.0.0")
	if got, err := OnRemote(r.Dir(), bare, "v1.0.0"); err != nil || got {
		t.Errorf("OnRemote = %v, %v before the push, want false, nil", got, err)
	}
	r.Git("push", "-q", bare, "refs/tags/v1.0.0")
	if got, err := OnRemote(r.Dir(), bare, "v1.0.0"); err != nil || !got {
		t.Errorf("OnRemote = %v, %v after the push, want true, nil", got, err)
	}
}
