package claims

const InstallByHand = installByHand

func AdviceFor(goos, goarch, here string) string { return installAdvice(goos, goarch, here) }
