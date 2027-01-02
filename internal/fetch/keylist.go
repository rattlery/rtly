package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/core/keyrules"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/move"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/ownerkey"
	"golang.org/x/sync/errgroup"
)

const (
	keysFolder = "keys"
	// clockBehind is how far the log's time must be ahead before the clock is called behind.
	clockBehind = int64(24 * time.Hour / time.Second)
)

var errOlderList = errors.New("the key list lacks a saved entry")

var errHubAway = Fail(ErrNetwork, "the hub does not answer")

// savedKeys is what the state folder holds for one owner.
type savedKeys struct {
	Records map[int64]string `json:"records"`
	Size    int64            `json:"size"`
	Warned  int64            `json:"warned"`
	// None says that the hub answered that the owner has no list, and Signs that a page or an entry
	// showed a key since, which ends the quiet that None gives.
	None  bool `json:"none"`
	Signs bool `json:"signs"`
}

// ownerRules is what one run learns once about the keys of an owner.
type ownerRules struct {
	history *keyrules.History
	marked  map[string]int64
	// unlisted is why there is no list for an owner that nothing is saved about.
	unlisted error
	changes  []keyrules.Change
	// now is the time the history was read at.
	now  int64
	once sync.Once
	said sync.Once
}

// movedNames is the one move of names this rtly knows, as checkMove holds the log's line to it.
func movedNames() move.Line { return move.Line{From: "", To: "github.com", Time: time.Time{}} }

// keyRun is what is learned once about key lists, by one client or by all that share it.
type keyRun struct {
	// hub and down are why the hub, and then every host, is not asked for key lists again.
	hub   atomic.Pointer[error]
	down  atomic.Pointer[error]
	lists sync.Map
	said  sync.Map
	// answered is set once one host has answered, and gate is held until then.
	answered atomic.Bool
	gate     sync.Mutex
}

func newKeyRun() keyRun {
	return keyRun{
		lists: sync.Map{}, said: sync.Map{}, gate: sync.Mutex{}, answered: atomic.Bool{},
		hub: atomic.Pointer[error]{}, down: atomic.Pointer[error]{},
	}
}

type sharedKeys struct{}

// ShareKeys makes the clients of one command ask for each key list once between them.
func ShareKeys(ctx context.Context) context.Context {
	run := newKeyRun()

	return context.WithValue(ctx, sharedKeys{}, &run)
}

func (c *Client) keyRun(ctx context.Context) *keyRun {
	if run, shared := ctx.Value(sharedKeys{}).(*keyRun); shared {
		return run
	}

	return &c.memo.keys
}

// ownerRules takes in seen the time of the log entry that is being judged, or 0.
func (c *Client) ownerRules(
	ctx context.Context, dir string, point checkpoint, owner string, seen int64,
) *ownerRules {
	once, _ := c.memo.owners.LoadOrStore(owner, &ownerRules{
		history: nil, changes: nil, now: 0, marked: nil, unlisted: nil,
		once: sync.Once{}, said: sync.Once{},
	})

	rules, ok := once.(*ownerRules)
	if !ok {
		panic("fetch: the key rules of " + owner + " are of another type")
	}

	rules.once.Do(func() { c.loadOwner(ctx, dir, point, owner, seen, rules) })

	return rules
}

func (c *Client) loadOwner(
	ctx context.Context,
	dir string,
	point checkpoint,
	owner string,
	seen int64,
	rules *ownerRules,
) {
	saved := c.readKeys(ctx, owner)
	before := maps.Clone(saved.Records)

	if c.Offline {
		c.sayOffline(ctx, owner, &saved)
	} else {
		c.refreshKeys(ctx, dir, point, owner, &saved, rules)
	}

	c.applyKeys(ctx, owner, &saved, before, seen, rules)
}

func (c *Client) sayOffline(ctx context.Context, owner string, saved *savedKeys) {
	damaged := ""
	if len(saved.Records) == 0 {
		damaged = c.damagedKeys(ctx, owner)
	}

	switch {
	case damaged != "":
		c.warnf(keysDamaged, owner, damaged)
	case len(saved.Records) > 0:
		c.warnf(keysOffline, owner, saved.Size)
	case !saved.None || saved.Signs:
		// Not counted as a check left out, which would fail an offline verify.
		c.memo.unasked.Do(func() { c.warnf(keysNeverSaved) })
	default:
	}
}

// refreshKeys adds to saved what the list has that is new, and says why when it cannot.
func (c *Client) refreshKeys(
	ctx context.Context,
	dir string,
	point checkpoint,
	owner string,
	saved *savedKeys,
	rules *ownerRules,
) {
	body, err := c.keyList(ctx, owner)
	held := len(saved.Records) > 0
	away := errors.As(err, new(unanswered))

	if away {
		err = errHubAway
	}

	// An owner saved as having no list is nothing to speak of until a version shows a key.
	if nothingToSay(err, saved) {
		rules.unlisted = err

		return
	}

	if !held && NeverPublished(err) {
		rules.unlisted = err

		c.saveNoList(owner, saved)

		return
	}

	if err == nil {
		err = c.checkKeyList(ctx, dir, point, owner, body, saved)
	}

	c.sayKeyList(ctx, owner, err, saved)
}

// nothingToSay tells whether a list that did not load is about an owner known to have none.
func nothingToSay(err error, saved *savedKeys) bool {
	return err != nil && !NeverPublished(err) &&
		len(saved.Records) == 0 && saved.None && !saved.Signs
}

func (c *Client) saveNoList(owner string, saved *savedKeys) {
	if !saved.None {
		saved.None = true
		// An owner without keys is nothing to speak of, also when nothing can be saved.
		_ = c.storeKeys(owner, saved) //nolint:errcheck // see above
	}
}

// noteSigns keeps that the owner shows keys although the hub had no list.
func (c *Client) noteSigns(owner string) {
	path := c.keysPath(owner)
	if path == "" {
		return
	}

	held := readSavedKeys(path)
	if !held.None || held.Signs || len(held.Records) > 0 {
		return
	}

	held.Signs = true
	c.writeKeys(owner, &held)

	if c.Offline {
		c.memo.unasked.Do(func() { c.warnf(keysNeverSaved) })
	}
}

// sayKeyList says why the list added nothing, and how old the rules are that stand in. A line
// is said once for all clients that share the run.
func (c *Client) sayKeyList(ctx context.Context, owner string, err error, saved *savedKeys) {
	if err == nil {
		return
	}

	run := c.keyRun(ctx)
	// An owner saved as having no list is named: a version of theirs shows a key now.
	allDown := run.down.Load() != nil || errors.Is(err, errHubAway)
	line := keyListLine(owner, err, saved, allDown && !saved.None)

	if _, said := run.said.LoadOrStore(line, true); !said {
		c.warnf("%s", line)
	}
}

func keyListLine(owner string, err error, saved *savedKeys, allDown bool) string {
	held, size := len(saved.Records) > 0, saved.Size

	switch {
	case errors.Is(err, errOlderList):
		return fmt.Sprintf(keysOlder, owner, size)
	case errors.Is(err, ErrVerify) && held:
		return fmt.Sprintf(keysContradict, owner, mismatch(err), size)
	case errors.Is(err, ErrVerify):
		return fmt.Sprintf(keysUnmatched, owner, mismatch(err))
	case held:
		return fmt.Sprintf(keysStale, owner, err, size)
	case allDown:
		return fmt.Sprintf(keysNoHost, err)
	default:
		return fmt.Sprintf(keysUnchecked, owner, err)
	}
}

// mismatch leaves out what the message around it says already.
func mismatch(err error) string { return strings.TrimPrefix(err.Error(), ErrVerify.Error()+": ") }

// keyList reads the list of an owner once in a run, also when there is none.
func (c *Client) keyList(ctx context.Context, owner string) ([]byte, error) {
	run := c.keyRun(ctx)
	read := sync.OnceValues(func() ([]byte, error) {
		return c.askKeyList(ctx, run, owner)
	})
	once, _ := run.lists.LoadOrStore(owner, read)

	first, ok := once.(func() ([]byte, error))
	if !ok {
		return read()
	}

	return first()
}

// askKeyList asks a host that does not serve key lists once in a run, whoever the owner is. The
// first read goes alone, so that many owners do not try such a host at once.
func (c *Client) askKeyList(ctx context.Context, run *keyRun, owner string) ([]byte, error) {
	if !run.answered.Load() {
		run.gate.Lock()
		defer run.gate.Unlock()
	}

	if down := run.down.Load(); down != nil {
		return nil, *down
	}

	// Nothing here is worth waiting for a busy or a quiet host.
	ctx = context.WithValue(ctx, noWait{}, true)
	path := "/keys/" + owner

	hubErr := run.hub.Load()
	if hubErr == nil {
		got, err := c.getHub(ctx, path, maxSmall)
		if !errors.Is(err, ErrNetwork) || errors.As(err, new(barred)) || ctx.Err() != nil {
			run.answered.Store(true)

			return got, err
		}

		run.hub.Store(&err)
		hubErr = &err
	}

	return c.keyListCopy(ctx, run, path, *hubErr)
}

// keyListCopy reads the static copy of a list that the hub did not give.
func (c *Client) keyListCopy(
	ctx context.Context, run *keyRun, path string, hubErr error,
) ([]byte, error) {
	copyBody, copyErr := c.getFiles(ctx, path, maxSmall)
	body, err := stoodIn(copyBody, copyErr, hubErr)

	// A 404 or a 403 is an answer about this path. Only a host that gave none is left alone.
	if errors.Is(copyErr, ErrNetwork) && !errors.As(copyErr, new(absent)) &&
		!errors.As(copyErr, new(oneSidedError)) && ctx.Err() == nil {
		run.down.Store(&err)
	} else {
		run.answered.Store(true)
	}

	return body, err
}

func openKeyList(body []byte, hubs []logcheck.Keys, owner string) (keyrules.List, error) {
	var (
		list keyrules.List
		err  = logcheck.ErrNoKey
	)

	for _, keys := range hubs {
		list, err = keyrules.OpenList(body, keys.Hybrid, owner)
		if err == nil {
			return list, nil
		}
	}

	return list, fmt.Errorf("%w: %w", ErrVerify, err)
}

// checkKeyList proves the entries of a served list, and saves each one as soon as it is proved.
func (c *Client) checkKeyList(
	ctx context.Context,
	dir string,
	point checkpoint,
	owner string,
	body []byte,
	saved *savedKeys,
) error {
	trusted, err := c.trust(ctx)
	if err != nil {
		return err
	}

	list, err := openKeyList(body, trusted.hubs, owner)
	if err != nil {
		return err
	}

	if !list.Holds(slices.Sorted(maps.Keys(saved.Records))) {
		return errOlderList
	}

	newer, rest := c.holding(ctx, dir, point, list)
	if newer.sealed != nil {
		point = newer
	}

	if point.sealed == nil {
		return rest
	}

	size := list.Size
	if rest != nil {
		size = max(saved.Size, min(point.Size, list.Size))
	}

	err = c.saveEntries(ctx, owner, point, list.Entries, size, saved)
	if err == nil && rest != nil {
		c.warnf(keysPart, owner, mismatch(rest), point.Size)
	}

	return err
}

// saveEntries proves the entries that the checkpoint holds, and saves each one once proved.
func (c *Client) saveEntries(
	ctx context.Context,
	owner string,
	point checkpoint,
	entries []int64,
	size int64,
	saved *savedKeys,
) error {
	if len(saved.Records) == 0 {
		saved.Size = size
	}

	for _, index := range entries {
		if _, checked := saved.Records[index]; checked || index >= point.Size {
			continue
		}

		record, err := c.keyRecord(ctx, index, point, owner)
		if err != nil {
			return err
		}

		saved.Records[index] = string(record)
		c.writeKeys(owner, saved)
	}

	if saved.Size != size {
		saved.Size = size
		c.writeKeys(owner, saved)
	}

	return nil
}

// holding reads the checkpoint once more if the list needs it, and says why entries stay past it.
func (c *Client) holding(
	ctx context.Context, dir string, point checkpoint, list keyrules.List,
) (checkpoint, error) {
	if point.sealed != nil && list.Below(point.Size) {
		return point, nil
	}

	last := list.Entries[len(list.Entries)-1]

	newer, err := c.covering(ctx, dir, &Want{
		Spec: Spec{
			Owner:   "",
			Name:    "",
			Version: "",
		},
		Version: "",
		SHA256:  "",
		Size:    -1,
		Index:   last,
	})
	if errors.Is(err, ErrUnwitnessed) {
		return newer, Fail(ErrNetwork, "the witness has not signed the log up to it yet")
	}

	return newer, err
}

func (c *Client) keyRecord(
	ctx context.Context, index int64, point checkpoint, owner string,
) ([]byte, error) {
	record, err := pastMirror(ctx, c, func(ctx context.Context) ([]byte, error) {
		record, _, err := c.provenRecord(ctx, index, point)

		return record, err
	})
	if NeverPublished(err) {
		return nil, fmt.Errorf("%w: the log has no entry %d", ErrVerify, index)
	}

	if err != nil {
		return nil, err
	}

	_, err = ownerChange(record, index, owner, point.sealed.trust.hubs)

	return record, err
}

func ownerChange(
	record []byte, index int64, owner string, hubs []logcheck.Keys,
) (keyrules.Change, error) {
	var none keyrules.Change

	line, err := openRecord(record, index, hubs)
	if err != nil {
		return none, fmt.Errorf("%w: log entry %d: %w", ErrVerify, index, err)
	}

	change, err := keyrules.ParseLine(line, index)
	if err != nil {
		return none, fmt.Errorf("%w: %w", ErrVerify, err)
	}

	if keyrules.Place(change.Owner, movedNames()) != owner {
		return none, fmt.Errorf("%w: log entry %d is of another owner", ErrVerify, index)
	}

	return change, nil
}

// keysPath is empty when there is no state folder.
func (c *Client) keysPath(owner string) string {
	parts := strings.Split(owner, "/")
	for i, part := range parts {
		// Windows keeps names such as aux and nul for devices, and no owner name holds "=".
		if !filepath.IsLocal(part) {
			parts[i] = "=" + part
		}
	}

	name := filepath.Join(parts...)
	if c.StateDir == "" || !filepath.IsLocal(name) {
		return ""
	}

	return filepath.Join(c.StateDir, keysFolder, name)
}

func readSavedKeys(path string) savedKeys {
	var saved savedKeys

	data, err := readShared(path)
	if err != nil || data == nil || json.Unmarshal(data, &saved) != nil {
		saved = savedKeys{Records: nil, Size: 0, Warned: 0, None: false, Signs: false}
	}

	if saved.Records == nil {
		saved.Records = map[int64]string{}
	}

	return saved
}

// damagedKeys names the saved file of an owner when it is there and cannot be used.
func (c *Client) damagedKeys(ctx context.Context, owner string) string {
	path := c.keysPath(owner)
	if path == "" {
		return ""
	}

	data, err := readShared(path)
	if err != nil || data == nil {
		return ""
	}

	var saved savedKeys

	if json.Unmarshal(data, &saved) != nil {
		return path
	}

	trusted, err := c.trust(ctx)
	if err != nil {
		return ""
	}

	for index, record := range saved.Records {
		_, err = ownerChange([]byte(record), index, owner, trusted.hubs)
		if err != nil {
			return path
		}
	}

	return ""
}

// readKeys takes nothing from a state that another hub's key sealed.
func (c *Client) readKeys(ctx context.Context, owner string) savedKeys {
	empty := savedKeys{Records: map[int64]string{}, Size: 0, Warned: 0, None: false, Signs: false}

	path := c.keysPath(owner)
	if path == "" {
		return empty
	}

	trusted, err := c.trust(ctx)
	if err != nil {
		return empty
	}

	saved := readSavedKeys(path)

	for index, record := range saved.Records {
		_, err = ownerChange([]byte(record), index, owner, trusted.hubs)
		if err != nil {
			return empty
		}
	}

	return saved
}

// writeKeys keeps what another run has saved meanwhile, so that no entry gets lost.
func (c *Client) writeKeys(owner string, saved *savedKeys) {
	err := c.storeKeys(owner, saved)
	if err != nil {
		c.memo.warned.Do(func() { c.warnf("cannot save to %s: %v", c.StateDir, err) })
	}
}

func (c *Client) storeKeys(owner string, saved *savedKeys) error {
	path := c.keysPath(owner)
	if path == "" {
		return nil
	}

	held := readSavedKeys(path)
	maps.Copy(held.Records, saved.Records)
	held.Size = max(held.Size, saved.Size)
	held.Warned = max(held.Warned, saved.Warned)
	held.None = held.None || saved.None
	held.Signs = held.Signs || saved.Signs

	data, err := json.Marshal(held)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), dirPerm)
	}

	if err == nil {
		err = save(path, data)
	}

	return err
}

// applyKeys checks the entries once, and tells what they say about the owner.
func (c *Client) applyKeys(
	ctx context.Context,
	owner string,
	saved *savedKeys,
	before map[int64]string,
	seen int64,
	rules *ownerRules,
) {
	if len(saved.Records) == 0 {
		return
	}

	trusted, err := c.trust(ctx)
	if err != nil {
		return
	}

	var changes []keyrules.Change

	for _, index := range slices.Sorted(maps.Keys(saved.Records)) {
		change, err := ownerChange([]byte(saved.Records[index]), index, owner, trusted.hubs)
		if err == nil {
			changes = append(changes, change)
		}
	}

	newest := seen
	for i := range changes {
		newest = max(newest, changes[i].At)
	}

	now := c.rulesTime(newest)
	rules.changes, rules.now = changes, now
	rules.history = keyrules.Replay(owner, movedNames(), changes, now)
	latest := rules.history.Judge(keyrules.Version{KeyID: "", Index: math.MaxInt64, At: now})
	rules.marked = markedSince(changes, latest.Ignored)

	for _, index := range latest.Ignored {
		c.warnf(keyIgnored, index, owner)
	}

	c.sayWaiting(ctx, owner, rules.history, latest.Waiting, now)

	c.sayKeyChange(ctx, owner, saved, changes, before, latest.Replaced, now)
}

// rulesTime is the later of this clock and logged, the newest time of a proved log entry. The hub
// dates the entries, so nobody on the network can move it forward.
func (c *Client) rulesTime(logged int64) int64 {
	local := hub.Now().Unix()
	if logged-local > clockBehind {
		c.memo.slow.Do(func() { c.warnf(clockSlow, dateOf(logged)) })
	}

	return max(local, logged)
}

type relayed struct{}

// Relayed marks a run whose warnings a program reads, so that none counts as told to a person.
func Relayed(ctx context.Context) context.Context { return context.WithValue(ctx, relayed{}, true) }

// IsRelayed tells whether the run was marked by Relayed.
func IsRelayed(ctx context.Context) bool { return ctx.Value(relayed{}) != nil }

// shows tells whether a warning reaches a person.
func (c *Client) shows() bool { return c.Warnings != nil && c.Warnings != io.Discard }

// markedSince gives for each marked key the log entry that its mark reaches back to.
func markedSince(changes []keyrules.Change, ignored []int64) map[string]int64 {
	marked := map[string]int64{}

	for i := range changes {
		change := &changes[i]
		if change.Kind == keyrules.KindCompromised && !slices.Contains(ignored, change.Index) {
			marked[change.KeyID] = change.Since
		}
	}

	return marked
}

func (c *Client) sayWaiting(
	ctx context.Context,
	owner string,
	history *keyrules.History,
	asked *keyrules.Request,
	now int64,
) {
	if asked == nil {
		return
	}

	text := newKeyOther
	if ctx.Value(freshUpload{}) != nil || holdsKey(history, now) {
		text = newKeyOwner
	}

	c.warnf(text, owner, asked.Index, dateOf(asked.Due))
}

func (c *Client) sayKeyChange(
	ctx context.Context,
	owner string,
	saved *savedKeys,
	changes []keyrules.Change,
	before map[int64]string,
	replaced *keyrules.Request,
	now int64,
) {
	if replaced == nil {
		return
	}

	knewOld := slices.ContainsFunc(changes, func(change keyrules.Change) bool {
		_, known := before[change.Index]

		return known && change.Kind == keyrules.KindAdd && change.Index < replaced.Index &&
			change.KeyID != replaced.KeyID
	})
	if !keyrules.TellsKeyChange(replaced, saved.Warned, knewOld, now) {
		return
	}

	c.warnf(keyChanged, owner, dateOf(replaced.Due), replaced.Index)

	if !c.shows() || IsRelayed(ctx) {
		return
	}

	saved.Warned = replaced.Index
	c.writeKeys(owner, saved)
}

func dateOf(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.DateOnly) }

// holdsKey says whether the key of this machine is registered for the owner.
func holdsKey(history *keyrules.History, now int64) bool {
	path, err := ownerkey.Path()
	if err != nil {
		return false
	}

	signer, err := ownerkey.Load(path)
	if err != nil {
		return false
	}

	verdict := history.Judge(keyrules.Version{
		KeyID: signer.Public().ID(), Index: math.MaxInt64, At: now,
	})

	return verdict.Required && !verdict.Unregistered && verdict.Removed == nil
}

// listVerdict is what the key list of the owner says about one logged version.
func (c *Client) listVerdict(
	ctx context.Context,
	dir string,
	point checkpoint,
	entry *Entry,
	want *Want,
	keyID string,
) (keyrules.Verdict, *ownerRules) {
	var (
		none      keyrules.Verdict
		loggedSec int64
	)

	logged, err := time.Parse(time.RFC3339, entry.Time)
	if err == nil {
		loggedSec = logged.Unix()
	}

	rules := c.ownerRules(ctx, dir, point, want.Spec.Owner, loggedSec)
	if rules.history == nil {
		return none, rules
	}

	history := rules.history
	if loggedSec > rules.now {
		history = keyrules.Replay(want.Spec.Owner, movedNames(), rules.changes,
			c.rulesTime(loggedSec))
	}

	version := keyrules.Version{KeyID: keyID, Index: want.Index, At: loggedSec}

	return history.Judge(version), rules
}

// judge is listVerdict with a signature noted first, since the read of a list is silent about an
// owner saved as having none.
func (c *Client) judge(
	ctx context.Context,
	dir string,
	point checkpoint,
	entry *Entry,
	want *Want,
	keyID string,
) (keyrules.Verdict, *ownerRules) {
	if entry.PublisherKey != "" || entry.PublisherSig != "" {
		c.noteSigns(want.Spec.Owner)
	}

	return c.listVerdict(ctx, dir, point, entry, want, keyID)
}

// sayUnlisted is for a version that shows keys where the owner has no list to be had.
func (c *Client) sayUnlisted(owner string, rules *ownerRules) {
	if rules.unlisted != nil {
		rules.said.Do(func() { c.warnf(keysUnchecked, owner, rules.unlisted) })
	}
}

// refuseListed stops what the list refuses, and warns about what it only doubts.
func (c *Client) refuseListed(
	verdict *keyrules.Verdict, rules *ownerRules, entry *Entry, want *Want, keyID string,
) error {
	err := removedKey(verdict, want)
	if err != nil {
		return err
	}

	if verdict.Marked && verdict.Refuse {
		return Fail(ErrVerify,
			fmt.Sprintf(keyRefused, want.Spec.Full(), want.Version, want.Spec.Owner))
	}

	c.sayDoubt(verdict, rules, entry, want, keyID)

	return nil
}

// sayDoubt warns once in a run about a version that the list doubts.
func (c *Client) sayDoubt(
	verdict *keyrules.Verdict, rules *ownerRules, entry *Entry, want *Want, keyID string,
) {
	absent := verdict.Required && entry.PublisherKey == "" && entry.PublisherSig == ""
	if !absent && !verdict.Marked && !verdict.Unregistered {
		return
	}

	owner, name := want.Spec.Owner, want.Spec.Full()
	if _, said := c.memo.noted.LoadOrStore("key "+name+"@"+want.Version, true); said {
		return
	}

	switch {
	case absent:
		c.warnf(keyAbsent, name, want.Version, owner)
	case verdict.Marked:
		c.warnf(keyMarked, name, want.Version, owner, keyID, rules.marked[keyID])
	default:
		c.warnf(keyUnknown, name, want.Version, keyID, owner)
	}
}

// removedKey refuses a version signed with a key that the list no longer has.
func removedKey(verdict *keyrules.Verdict, want *Want) error {
	name := want.Spec.Full()

	switch gone := verdict.Removed; {
	case gone != nil && gone.Due != 0:
		return Fail(ErrVerify, fmt.Sprintf(keyReplaced, name, want.Spec.Owner, gone.From))
	case gone != nil:
		return Fail(ErrVerify, fmt.Sprintf(keyRevoked, name, gone.From))
	default:
	}

	return nil
}

// WarmKeys reads the key lists of these owners at once, which the checks then take from memory.
func (c *Client) WarmKeys(ctx context.Context, specs []Spec) {
	if c.Offline {
		return
	}

	var group errgroup.Group

	group.SetLimit(warmReads)

	for _, owner := range ownersOf(specs) {
		group.Go(func() error {
			_, err := c.keyList(ctx, owner)

			return err
		})
	}

	_ = group.Wait() //nolint:errcheck // the check that needs the list says what went wrong
}

func ownersOf(specs []Spec) []string {
	owners := make([]string, 0, len(specs))
	for _, spec := range specs {
		owners = append(owners, spec.Owner)
	}

	slices.Sort(owners)

	return slices.Compact(owners)
}

// warmKeyEntries reads ahead the entries that the saved state of an owner does not hold yet.
func (c *Client) warmKeyEntries(
	ctx context.Context, group *errgroup.Group, specs []Spec, point checkpoint,
) {
	if point.sealed == nil {
		return
	}

	for _, owner := range ownersOf(specs) {
		body, err := c.keyList(ctx, owner)
		if err != nil {
			continue
		}

		list, err := openKeyList(body, point.sealed.trust.hubs, owner)
		if err != nil {
			continue
		}

		saved := c.readKeys(ctx, owner)

		for _, index := range list.Entries {
			if _, checked := saved.Records[index]; checked || index >= point.Size {
				continue
			}

			group.Go(func() error {
				_, _, err := c.provenRecord(ctx, index, point)

				return err
			})
		}
	}
}
