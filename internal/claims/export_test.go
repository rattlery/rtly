package claims

func HandInstall() string { return installByHand() }

func AdviceFor(goos, goarch, here string) string { return installAdvice(goos, goarch, here) }
