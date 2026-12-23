package fetch_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestACheckpointWithoutAPostQuantumLineWarnsOnceAndGoesOn(t *testing.T) {
	t.Parallel()

	hub := newHub(t)

	var warned bytes.Buffer

	for range 2 {
		client := hub.Client()
		client.Warnings = &warned

		_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
		if err != nil {
			t.Fatal(err)
		}
	}

	if strings.Count(warned.String(), "no post-quantum signature") != 1 {
		t.Fatal(warned.String())
	}
}
