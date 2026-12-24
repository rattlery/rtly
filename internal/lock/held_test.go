package lock_test

import (
	"os"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lock"
)

func TestALockSomeoneReadsIsReplacedOnceTheyLetGo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := lock.Replace(dir, []byte("old"))
	if err != nil {
		t.Fatal(err)
	}

	reader, err := os.Open(lock.Path(dir))
	if err != nil {
		t.Fatal(err)
	}

	time.AfterFunc(200*time.Millisecond, func() {
		_ = reader.Close() //nolint:errcheck // a reader
	})

	err = lock.Replace(dir, []byte("new"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(lock.Path(dir))
	if err != nil || string(got) != "new" {
		t.Errorf("holds %q %v", got, err)
	}
}
