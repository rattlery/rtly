package fetchtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/keyrules"
	"github.com/rattlery/core/publish"
)

// Key is a publisher key of an owner.
type Key struct {
	Signer hybrid.Signer
	ID     string
	Text   string
}

func NewKey(tb testing.TB) *Key {
	tb.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		tb.Fatal(err)
	}

	text, err := signer.Public().MarshalText()
	if err != nil {
		tb.Fatal(err)
	}

	return &Key{Signer: signer, ID: signer.Public().ID(), Text: string(text)}
}

func (k *Key) Sign(tb testing.TB, message []byte) string {
	tb.Helper()

	sig, err := hybrid.Sign(k.Signer, hybrid.ContextStatement, message)
	if err != nil {
		tb.Fatal(err)
	}

	return canon.EncodeBase64(sig)
}

// newChange is a change of the kind that nothing signed.
func newChange(kind, owner string, when time.Time) *keyrules.Change {
	return &keyrules.Change{
		Kind: kind, Owner: owner, Name: "", KeyID: "", Key: "", By: "", Setting: "",
		Signature: "", Signed: when.Unix(), Since: 0, Index: 0, At: 0,
	}
}

// KeyEntry logs a key change as made at when, and gives its number.
func (h *Hub) KeyEntry(tb testing.TB, change *keyrules.Change, when time.Time) int64 {
	tb.Helper()

	fields := map[string]any{
		"kind": change.Kind, "owner": change.Owner,
		"time": when.UTC().Format("2006-01-02T15:04:05Z"),
	}

	for name, value := range map[string]string{
		"by": change.By, "key": change.Key, "key_id": change.KeyID,
		"setting": change.Setting, "signature": change.Signature,
	} {
		if value != "" {
			fields[name] = value
		}
	}

	if change.Signed != 0 {
		fields["signed"] = change.Signed
	}

	if change.Since != 0 {
		fields["since"] = change.Since
	}

	line, err := json.Marshal(fields)
	if err != nil {
		tb.Fatal(err)
	}

	return h.appendRecord(tb, string(line))
}

// AddKey logs a key, signed by signer unless it is the first one.
func (h *Hub) AddKey(tb testing.TB, owner string, key, signer *Key, when time.Time) int64 {
	tb.Helper()

	change := newChange(keyrules.KindAdd, owner, when)
	change.KeyID, change.Key = key.ID, key.Text

	if signer != nil {
		change.By = signer.ID
		change.Signature = signer.Sign(tb, keyrules.Message("add", owner, key.ID, change.Signed))
	}

	return h.KeyEntry(tb, change, when)
}

func (h *Hub) ResetKey(tb testing.TB, owner string, key *Key, when time.Time) int64 {
	tb.Helper()

	change := newChange(keyrules.KindReset, owner, when)
	change.KeyID, change.Key = key.ID, key.Text
	change.Signature = key.Sign(tb, keyrules.Message("reset", owner, key.ID, change.Signed))

	return h.KeyEntry(tb, change, when)
}

// RemoveUnsigned logs a removal that no key signed, as a lying hub would.
func (h *Hub) RemoveUnsigned(tb testing.TB, owner string, key *Key, when time.Time) int64 {
	tb.Helper()

	change := newChange(keyrules.KindRemove, owner, when)
	change.KeyID, change.Signed = key.ID, 0

	return h.KeyEntry(tb, change, when)
}

func (h *Hub) RemoveKey(tb testing.TB, owner string, key, signer *Key, when time.Time) int64 {
	tb.Helper()

	change := newChange(keyrules.KindRemove, owner, when)
	change.KeyID, change.By = key.ID, signer.ID
	change.Signature = signer.Sign(tb, keyrules.Message("remove", owner, key.ID, change.Signed))

	return h.KeyEntry(tb, change, when)
}

func (h *Hub) MarkKey(
	tb testing.TB, owner string, key, signer *Key, since int64, when time.Time,
) int64 {
	tb.Helper()

	change := newChange(keyrules.KindCompromised, owner, when)
	change.KeyID, change.By, change.Since = key.ID, signer.ID, since
	change.Signature = signer.Sign(tb,
		keyrules.CompromisedMessage(owner, key.ID, since, change.Signed))

	return h.KeyEntry(tb, change, when)
}

func (h *Hub) RefuseMarked(tb testing.TB, owner string, signer *Key, when time.Time) int64 {
	tb.Helper()

	return h.refuseSetting(tb, owner, "on", signer, when)
}

func (h *Hub) AllowMarked(tb testing.TB, owner string, signer *Key, when time.Time) int64 {
	tb.Helper()

	return h.refuseSetting(tb, owner, "off", signer, when)
}

func (h *Hub) refuseSetting(
	tb testing.TB, owner, setting string, signer *Key, when time.Time,
) int64 {
	tb.Helper()

	change := newChange(keyrules.KindRefuse, owner, when)
	change.By, change.Setting = signer.ID, setting
	change.Signature = signer.Sign(tb,
		keyrules.Message("refuse-"+setting, owner, "", change.Signed))

	return h.KeyEntry(tb, change, when)
}

// ListKeys serves a key list of the owner, signed by the hub.
func (h *Hub) ListKeys(tb testing.TB, owner string, entries ...int64) {
	tb.Helper()

	data, err := keyrules.SealList(h.signer, owner, slices.Sorted(slices.Values(entries)),
		int64(len(h.records)))
	if err != nil {
		tb.Fatal(err)
	}

	h.ServeList(owner, data)
}

// ServeList serves data as the key list of the owner, and nothing for nil data.
func (h *Hub) ServeList(owner string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.lists[owner] = data
}

// FailKeys answers every key list with status, and serves them again for 0.
func (h *Hub) FailKeys(status int) { h.keyStatus.Store(int64(status)) }

// KeyAsks gives the owners whose lists were asked for, and forgets them.
func (h *Hub) KeyAsks() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	asked := h.asked
	h.asked = nil
	slices.Sort(asked)

	return asked
}

// AddSigned publishes one version of full under the key.
func (h *Hub) AddSigned(
	tb testing.TB, full, version string, data []byte, key *Key, when time.Time,
) int64 {
	tb.Helper()

	h.signWith = key
	defer func() { h.signWith = nil }()

	h.release(tb, full, version,
		&Release{Time: when, Claims: "{}", Data: data}, [2]string{"", ""})

	return h.Index
}

func keySignature(tb testing.TB, key *Key, full, version, hexSum, claims string) string {
	tb.Helper()

	message, err := publish.ClaimsMessage(full, version, hexSum, publish.ClaimsHash([]byte(claims)))
	if err != nil {
		tb.Fatal(err)
	}

	return fmt.Sprintf(`,"publisher_key":%q,"publisher_sig":%q`, key.Text, key.Sign(tb, message))
}

func (h *Hub) keyRoutes(tb testing.TB, mux *http.ServeMux) {
	tb.Helper()

	mux.HandleFunc("/keys/", func(resp http.ResponseWriter, req *http.Request) {
		owner := strings.TrimPrefix(req.URL.Path, "/keys/")

		h.mu.Lock()
		h.asked = append(h.asked, owner)
		data := h.lists[owner]
		h.mu.Unlock()

		status := int(h.keyStatus.Load())

		switch {
		case status != 0:
			http.Error(resp, "no", status)
		case data == nil:
			http.NotFound(resp, req)
		default:
			h.write(tb, resp, req, data)
		}
	})
}
