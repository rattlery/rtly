package initman_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInferFixesNameVersionAndReadsTwoLicences(t *testing.T) {
	t.Parallel()

	for given, want := range map[string]string{"": "0.1.0", "v1.0": "1.0.0", "2": "2.0.0"} {
		dir := project(t)
		put(t, dir, "LICENSE-APACHE", "Apache License\nVersion 2.0\n")
		put(t, dir, "LICENSE-MIT", "Permission is hereby granted, free of charge\n")

		opts := options()
		opts.Name, opts.Version, opts.License = "github.com/acme/my_json.rt", given, ""

		err := initman.Infer(t.Context(), dir, opts)
		if err != nil || opts.Version != want || opts.Name != "github.com/acme/my-json-rt" ||
			opts.License != "Apache-2.0 OR MIT" || !strings.Contains(strings.Join(opts.Notes, ";"), want) {
			t.Errorf("%q: %+v %v %v", given, opts, opts.Notes, err)
		}
	}
}
