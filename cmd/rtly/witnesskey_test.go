package main

import (
	"os"
	"slices"
	"testing"
)

func TestTakeWitnessKeysStripsFlagAndSetsEnv(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	rest, err := takeWitnessKeys(
		[]string{"--witness-key", "a+b+c", "add", "--witness-key=d+e+f", "acme/lib"},
	)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(rest, []string{"add", "acme/lib"}) {
		t.Fatalf("rest %q", rest)
	}

	if got := os.Getenv("RTLY_WITNESS_KEYS"); got != "a+b+c d+e+f" {
		t.Fatalf("env %q", got)
	}
}

func TestTakeWitnessKeysLeavesOtherArgs(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	rest, err := takeWitnessKeys([]string{"verify"})
	if err != nil || !slices.Equal(rest, []string{"verify"}) ||
		os.Getenv("RTLY_WITNESS_KEYS") != "" {
		t.Fatalf("rest %q err %v", rest, err)
	}
}
