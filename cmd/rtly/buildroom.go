package main

import (
	"os"
	"path/filepath"
)

// buildRoom picks the folder the Bazel build works in: the temp folder, or one in rtly's own
// cache when the temp folder cannot hold the build and the user named no other.
func (r *bazelRunner) buildRoom() string {
	temp := os.TempDir()
	if os.Getenv("TMPDIR") != "" {
		return temp
	}

	free, known := r.freeIn(temp)
	small := known && free < buildNeeds

	memory := r.onMemory(temp)
	if !small && !memory {
		return temp
	}

	work, ok := r.ownRoom()
	if !ok {
		return temp
	}

	switch {
	case r.warn == nil:
	case memory:
		r.warn.Printf("%s is a memory disk, so rtly builds in %s and empties it afterwards.",
			temp, work)
	default:
		r.warn.Printf("%s has %.1f GB free, so rtly builds in %s and empties it afterwards.",
			temp, float64(free)/gigabyte, work)
	}

	return work
}

// ownRoom is a folder in rtly's cache that can hold the build.
func (r *bazelRunner) ownRoom() (string, bool) {
	work, err := filepath.Abs(filepath.Join(filepath.Dir(r.cache), "work"))
	if err != nil || os.MkdirAll(work, ownerDir) != nil || r.onMemory(work) {
		return "", false
	}

	free, known := r.freeIn(work)

	return work, known && free >= buildNeeds
}

func (r *bazelRunner) freeIn(dir string) (uint64, bool) {
	if r.free != nil {
		return r.free(dir)
	}

	return freeBytes(dir)
}

func (r *bazelRunner) onMemory(dir string) bool {
	if r.memory != nil {
		return r.memory(dir)
	}

	return memoryDisk(dir)
}
