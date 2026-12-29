package bazel

// What a new or taken over project starts with.
const (
	ModuleHead = "\n# After cloning, run rtly fetch: it links the Rattle toolchain at .rtly/rattle, which is not in git.\n"
	// RattleModule has the only way Bazel finds rattle: the link that rtly toolchain install makes.
	RattleModule = ModuleHead + `bazel_dep(name = "rattle")
local_path_override(module_name = "rattle", path = ".rtly/rattle")
`
	GitIgnore = "bazel-*\n.rtly/\n"
	// TestOutput is there because Bazel otherwise only names a log file for a failed test.
	TestOutput = "test --test_output=errors\n"
)
