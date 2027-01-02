package fetch

const (
	keysOffline    = "offline, the key rules of %s date from log size %d"
	keysNeverSaved = "offline, not checked: key rules of owners this machine has no saved answer for"
	keysStale      = "could not load the key list of %s: %v. Using the key rules saved at log size %d."
	keysUnchecked  = "key rules not checked: could not load the key list of %s: %v"
	keysNoHost     = "key rules not checked for owners with no saved answer: no host gave a key list: %v"
	keysDamaged    = "offline, key rules of %s not checked: %s is damaged. Delete it and run without --offline."
	keysOlder      = "the key list of %s is older than the one saved (log size %d). Using the saved one."
	keysContradict = "the key list of %s does not match the log: %v. Using the key rules saved at log size %d."
	keysUnmatched  = "key rules not checked: the key list of %s does not match the log: %v"
	keysPart       = "not all of the key list of %s is checked: %v. Only its entries below log size %d count."
	clockSlow      = "the clock of this machine is behind: the log already has an entry of %s, " +
		"so key rules are read as of that date."
	keyIgnored = "log entry %d changes the keys of %s without a valid signature by a registered key. " +
		"Ignoring that change."
	keyUnknown = "%s@%s is signed by key %s, which is not in the key list of %s that rtly has. " +
		"The list may be out of date, the clock of this machine may be behind, or the owner never registered it."
	keyAbsent = "%s@%s has no publisher signature, though the key rules of %s that rtly has ask for one"

	// newKeyOwner is where the cancel command goes once it exists.
	newKeyOwner = "a new signing key was asked for %s (log entry %d). It counts from %s. " +
		"If that was not you, write to security@rattlery.dev."
	newKeyOther = "a new signing key was asked for %s (log entry %d). It counts from %s " +
		"unless a registered key cancels it."
	keyChanged = "signing key changed: %s uses a new key since %s (log entry %d), asked for without the old key."

	keyMarked  = "%s@%s is signed with a compromised key: %s marked key %s from log entry %d"
	keyRefused = "%s@%s is signed with a compromised key, and %s has rtly refuse such versions. " +
		"Pick another version."
	keyReplaced = "%s is signed by a key that %s replaced (log entry %d)"
	keyRevoked  = "%s is signed by a key revoked at log entry %d"
	keyNeeded   = "%s needs a publisher key signature and the log entry has none: " +
		"ask the publisher to publish a signed version"
)
