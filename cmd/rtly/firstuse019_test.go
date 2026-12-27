package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestRemoveKeepsTheRegistriesThatNewWrote(t *testing.T) {
	t.Chdir(t.TempDir())

	written := "try-import %workspace%/.rtly/bazelrc\r\n" + strings.ReplaceAll(
		newRC+strings.Join(bazel.RegistryLines(), "\n")+"\n", "\n", "\r\n")
	put(t, bazelRC, written)

	err := dropEmptyRegistries()
	if err != nil || readText(t, bazelRC) != written {
		t.Fatalf("%v %q", err, readText(t, bazelRC))
	}
}
