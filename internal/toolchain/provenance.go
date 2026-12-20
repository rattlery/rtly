package toolchain

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	oidcIssuer   = "https://token.actions.githubusercontent.com"
	workflowSAN  = `^https://github\.com/rattlery/toolchain/\.github/workflows/release\.yml@refs/tags/v\d+\.\d+\.\d+$`
	logThreshold = 1
)

type Sigstore struct{}

func (Sigstore) Verify(_ context.Context, data []byte, sha256Hex string) error {
	digest, err := hex.DecodeString(sha256Hex)
	if err != nil {
		return fmt.Errorf("digest: %w", err)
	}

	var parsed bundle.Bundle

	err = parsed.UnmarshalJSON(data)
	if err != nil {
		return fmt.Errorf("read attestation: %w", err)
	}

	trusted, err := root.FetchTrustedRoot()
	if err != nil {
		return fmt.Errorf("fetch the Sigstore trust root: %w", err)
	}

	verifier, err := verify.NewVerifier(trusted,
		verify.WithSignedCertificateTimestamps(logThreshold),
		verify.WithTransparencyLog(logThreshold),
		verify.WithObserverTimestamps(logThreshold),
	)
	if err != nil {
		return fmt.Errorf("verifier: %w", err)
	}

	identity, err := verify.NewShortCertificateIdentity(oidcIssuer, "", "", workflowSAN)
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}

	_, err = verifier.Verify(&parsed, verify.NewPolicy(
		verify.WithArtifactDigest("sha256", digest),
		verify.WithCertificateIdentity(identity),
	))
	if err != nil {
		return fmt.Errorf("attestation: %w", err)
	}

	return nil
}
