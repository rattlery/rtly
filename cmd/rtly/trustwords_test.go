package main

import (
	"strings"
	"testing"
)

func TestStandingNamesProofAndTrustApart(t *testing.T) {
	t.Parallel()

	done := &hubRecheck{ //nolint:exhaustruct_v5 // only the verdict counts
		Status:    recheckDone,
		CheckedAt: "",
		Reason:    "",
		Proved:    1,
		Total:     1,
		Differs:   0,
	}
	skip := &hubRecheck{ //nolint:exhaustruct_v5 // only the verdict counts
		Status:    recheckSkip,
		CheckedAt: "",
		Reason:    "",
		Proved:    0,
		Total:     0,
		Differs:   0,
	}

	queued := &hubRecheck{Status: recheckQueue} //nolint:exhaustruct_v5 // status only
	running := &hubRecheck{Status: recheckBusy} //nolint:exhaustruct_v5 // status only

	for _, each := range []struct {
		check     *hubRecheck
		tier, via string
		want      standing
	}{
		{nil, tierProved, "laptop", standing{Proof: wordPublisher, Trust: wordSigned, Recheck: wordUnchecked, Note: ""}},
		{queued, tierProved, viaCI, standing{Proof: wordPublisher, Trust: trustWord(viaCI), Recheck: "Queued", Note: ""}},
		{running, tierProved, viaCI, standing{
			Proof: wordPublisher, Trust: trustWord(viaCI), Recheck: "Being re-checked now", Note: "",
		}},
		{done, tierProved, viaCI, standing{Proof: wordPublisher, Trust: "ci-built", Recheck: wordRechecked, Note: ""}},
		{done, tierProved, viaImport, standing{
			Proof: "Proved at import", Trust: trustImported, Recheck: wordRechecked, Note: "",
		}},
		{nil, tierUnchecked, viaImport, standing{
			Proof: "Not checked", Trust: trustImported, Recheck: wordUnchecked, Note: "",
		}},
		{nil, "differs", viaImport, standing{
			Proof: "Proved at import", Trust: trustImported, Recheck: "Re-check failed", Note: "",
		}},
		{skip, tierUnchecked, viaImport, standing{
			Proof: "Not checked", Trust: trustImported, Recheck: "Cannot be re-checked", Note: "",
		}},
		{nil, "none", "laptop", standing{Proof: "No proofs listed", Trust: wordSigned, Recheck: wordUnchecked, Note: ""}},
	} {
		got := standingOf(each.tier, each.via, each.check)
		if got != each.want {
			t.Errorf("%s via %s = %+v, want %+v", each.tier, each.via, got, each.want)
		}
	}
}

func TestDoctorAskedAboutPublishing(t *testing.T) {
	t.Setenv("RTLY_HUB", "http://127.0.0.1:1")
	t.Setenv("PATH", t.TempDir())

	code, out, _ := runCLI(t, cmdDoctor, flagPublish, flagJSON)
	if code == exitOK || !strings.Contains(out, `"can_publish": false`) ||
		!strings.Contains(out, `"code": `) {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func TestJSONFailuresCarryACode(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, name := range []string{cmdVerify, cmdAudit, cmdAdd} {
		code, out, _ := runCLI(t, name, flagJSON)
		if code == exitOK || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"code": `) {
			t.Errorf("%s: code %d, out %q", name, code, out)
		}
	}
}
