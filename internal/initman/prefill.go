package initman

// Prefill states what the other tool's file stated, where no flag and no MODULE.bazel says it.
func (pkg *Package) Prefill(dir string, opts *Options) {
	if moduleField(dir, keyVersion) == "" {
		fill(&opts.Version, pkg.Version)
	}

	fill(&opts.License, pkg.License)
	fill(&opts.Description, pkg.Description)

	if opts.Keywords == nil {
		opts.Keywords = pkg.Keywords
	}
}
