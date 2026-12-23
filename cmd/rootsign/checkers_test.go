package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

const dropFlag = "-drop-checker"

type rootCase struct {
	sign   *signing
	vault  *int
	root   keyPair
	hub    keyPair
	first  keyPair
	second keyPair
	dir    string
	live   []byte
}

func newRootCase(t *testing.T) *rootCase {
	t.Helper()

	pairs := make([]keyPair, 0, 4)
	for range cap(pairs) {
		pairs = append(pairs, writeKeyPair(t, t.TempDir()))
	}

	loads := 0
	desk := &rootCase{
		sign: nil, vault: &loads, dir: t.TempDir(), live: nil,
		root: pairs[0], hub: pairs[1], first: pairs[2], second: pairs[3],
	}
	desk.live = desk.signed(t, 2, desk.first.pub, desk.second.pub)
	desk.sign = &signing{
		store: vault{load: func() ([]byte, error) {
			loads++

			return readFile(desk.root.path)
		}, save: nil},
		run: nil, out: new(bytes.Buffer), builtin: desk.root.pub,
		served: func(context.Context) ([]byte, error) { return desk.live, nil },
	}

	return desk
}

func (desk *rootCase) signed(t *testing.T, version int, checkers ...hybrid.PublicKey) []byte {
	t.Helper()

	text, err := readFile(desk.root.path)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := hybrid.ParseKeyFile(text)
	if err != nil {
		t.Fatal(err)
	}

	var file root.File

	file.Version = version
	file.Root.Keys = []hybrid.PublicKey{desk.root.pub}
	file.Hub.Origin = "example.org/log"
	file.Hub.Keys = []hybrid.PublicKey{desk.hub.pub}
	file.Recheck.Keys = checkers
	file.Sources = []root.Source{{API: "", Static: "https://files.example.org"}}

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func pubFile(pair keyPair) string { return strings.TrimSuffix(pair.path, ".key") + ".pub" }

func (desk *rootCase) make(t *testing.T, version int, args ...string) ([]string, error) {
	t.Helper()

	live, err := root.Verify(desk.live, []hybrid.PublicKey{desk.root.pub}, 1)
	if err != nil {
		t.Fatal(err)
	}

	spec := filepath.Join(desk.dir, "spec.json")
	witness := filepath.Join(desk.dir, "witness.vkey")
	out := filepath.Join(desk.dir, "root.json")

	for path, text := range map[string]string{
		spec: `{"version":` + strconv.Itoa(version) +
			`,"hub":{"origin":"example.org/log"},"sources":[{"static":"https://files.example.org"}]}`,
		witness: testWitness(t),
	} {
		err = os.WriteFile(path, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	args = append(args, "-spec", spec, "-hub", pubFile(desk.hub), "-witness", witness, "-out", out)

	err = desk.sign.rootFile(t.Context(), args, desk.live)
	if err != nil {
		return nil, err
	}

	data, err := readFile(out)
	if err != nil {
		t.Fatal(err)
	}

	file, err := root.Verify(data, []hybrid.PublicKey{desk.root.pub}, live.Version+1)
	if err != nil {
		t.Fatal(err)
	}

	return ids(file.Recheck.Keys...), nil
}

func testWitness(t *testing.T) string {
	t.Helper()

	live, err := root.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	file, err := root.Verify(root.Live(), []hybrid.PublicKey{live}, 1)
	if err != nil {
		t.Fatal(err)
	}

	return file.Witnesses.Keys[0]
}

func ids(keys ...hybrid.PublicKey) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key.ID())
	}

	return out
}

func (desk *rootCase) printed(t *testing.T) string {
	t.Helper()

	out, ok := desk.sign.out.(*bytes.Buffer)
	if !ok {
		t.Fatal("the output is not a buffer")
	}

	return out.String()
}

func TestAddingACheckerKeyKeepsTheOthers(t *testing.T) {
	t.Parallel()

	desk := newRootCase(t)
	third, fourth := writeKeyPair(t, t.TempDir()), writeKeyPair(t, t.TempDir())

	got, err := desk.make(t, 3, "-checker", pubFile(third)+","+pubFile(fourth))

	want := ids(desk.first.pub, desk.second.pub, third.pub, fourth.pub)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v, got %v, want %v", err, got, want)
	}

	text := "re-check keys of the new root file: 4\n  " + want[0] + " kept\n  " + want[1] +
		" kept\n  " + want[2] + " added\n  " + want[3] + " added\n"
	if desk.printed(t) != text {
		t.Fatalf("printed %q", desk.printed(t))
	}
}

func TestDroppingACheckerKeyKeepsTheOthers(t *testing.T) {
	t.Parallel()

	desk := newRootCase(t)

	got, err := desk.make(t, 3, dropFlag, desk.first.pub.ID())
	if err != nil || !slices.Equal(got, ids(desk.second.pub)) {
		t.Fatalf("%v, got %v", err, got)
	}

	if !strings.Contains(desk.printed(t), "no longer named: "+desk.first.pub.ID()) {
		t.Fatalf("printed %q", desk.printed(t))
	}
}

func TestARootFileWithoutCheckerFlagsKeepsTheList(t *testing.T) {
	t.Parallel()

	desk := newRootCase(t)

	got, err := desk.make(t, 3)
	if err != nil || !slices.Equal(got, ids(desk.first.pub, desk.second.pub)) {
		t.Fatalf("%v, got %v", err, got)
	}
}

func TestTheNewestRootFileGivesTheCheckerKeys(t *testing.T) {
	t.Parallel()

	desk := newRootCase(t)
	third := writeKeyPair(t, t.TempDir())
	served := desk.signed(t, 3, desk.second.pub, third.pub)
	desk.sign.served = func(context.Context) ([]byte, error) { return served, nil }

	got, err := desk.make(t, 4)
	if err != nil || !slices.Equal(got, ids(desk.second.pub, third.pub)) {
		t.Fatalf("%v, got %v", err, got)
	}
}

func TestAWrongCheckerChangeSignsNothing(t *testing.T) {
	t.Parallel()

	desk := newRootCase(t)
	first, second := desk.first.pub.ID(), desk.second.pub.ID()

	for _, one := range []struct {
		want error
		args []string
	}{
		{errListed, []string{"-checker", pubFile(desk.first)}},
		{errNotListed, []string{dropFlag, desk.hub.pub.ID()}},
		{errNotListed, []string{dropFlag, first + "," + first}},
		{errNoChecker, []string{dropFlag, first + "," + second}},
	} {
		_, err := desk.make(t, 3, one.args...)
		if !errors.Is(err, one.want) {
			t.Fatalf("%v: got %v", one.args, err)
		}
	}

	if *desk.vault != 0 {
		t.Fatal("the root key was read")
	}
}

func TestTheCheckerListIsPrintedBeforeTheRootKeyIsRead(t *testing.T) {
	t.Parallel()

	desk := newRootCase(t)
	desk.sign.store.load = func() ([]byte, error) {
		if !strings.Contains(desk.printed(t), desk.second.pub.ID()+" kept") {
			t.Error("the root key was read before the list was printed")
		}

		return nil, errVault
	}

	_, err := desk.make(t, 3)
	if !errors.Is(err, errVault) {
		t.Fatalf("got %v", err)
	}
}
