package fetchtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/core/publish"
)

const (
	maxUpload   = 1 << 26
	signedForms = 2
)

type Upload struct {
	Name      string
	Version   string
	Claims    string
	Folder    string
	Signature string
	Archive   []byte
	Size      int64
}

type refusal struct {
	code    string
	message string
	status  int
}

const badRequest = "BAD_REQUEST"

var (
	errNotGzip  = errors.New("archive is not gzip")
	errRefused  = errors.New("archive refused")
	errNoManif  = errors.New("archive has no rattlery.json")
	errManifest = errors.New("manifest refused")
)

func (h *Hub) publish(tb testing.TB) http.HandlerFunc {
	tb.Helper()

	return func(resp http.ResponseWriter, req *http.Request) {
		h.take(tb, resp, req)
	}
}

func (h *Hub) take(tb testing.TB, resp http.ResponseWriter, req *http.Request) {
	tb.Helper()

	got, denied := readUpload(resp, req)
	if denied != nil {
		reply(resp, denied, nil)

		return
	}

	sum, err := got.inspect()
	if err != nil {
		reply(
			resp,
			&refusal{
				code:    "ARCHIVE_INVALID",
				message: err.Error(),
				status:  http.StatusUnprocessableEntity,
			},
			nil,
		)

		return
	}

	denied = h.checkSignature(got, sum)
	if denied != nil {
		reply(resp, denied, nil)

		return
	}

	h.Uploads = append(h.Uploads, *got)

	index := h.appendRecord(
		tb,
		fmt.Sprintf(`{"kind":"publish","name":%q,"version":%q,"sha256":%q,"size":%d}`,
			got.Name, got.Version, sum, got.Size),
	)

	body, err := json.Marshal(map[string]any{
		"name": got.Name, "version": got.Version, "sha256": sum, "url": "", "entry": "",
		"index": index,
	})
	if err != nil {
		tb.Error(err)
	}

	resp.Header().Set("Content-Type", "application/json")
	h.write(tb, resp, req, body)
}

func readUpload(resp http.ResponseWriter, req *http.Request) (*Upload, *refusal) {
	req.Body = http.MaxBytesReader(resp, req.Body, maxUpload)

	err := req.ParseMultipartForm(maxUpload) //nolint:gosec // the body is capped above
	if err != nil {
		return nil, &refusal{
			code:    badRequest,
			message: "upload is not multipart",
			status:  http.StatusBadRequest,
		}
	}

	file, _, err := req.FormFile("archive")
	if err != nil {
		return nil, &refusal{
			code:    badRequest,
			message: "archive is missing",
			status:  http.StatusBadRequest,
		}
	}

	defer file.Close() //nolint:errcheck // test hub

	data, err := io.ReadAll(file)
	if err != nil {
		return nil, &refusal{
			code:    badRequest,
			message: "archive is unreadable",
			status:  http.StatusBadRequest,
		}
	}

	return &Upload{
		Name: "", Version: "", Size: 0, Archive: data,
		Claims: req.FormValue("claims"), Signature: req.FormValue("signature"),
		Folder: req.FormValue("folder"),
	}, nil
}

func (h *Hub) checkSignature(got *Upload, sum string) *refusal {
	if got.Signature == "" {
		if h.KeyRequired {
			return &refusal{
				code:    "KEY_REQUIRED",
				message: got.Name + " needs a signature by a registered key",
				status:  http.StatusForbidden,
			}
		}

		return nil
	}

	raw, err := canon.DecodeBase64(got.Signature)
	if err != nil {
		return &refusal{
			code:    "BAD_SIGNATURE",
			message: "signature is not base64",
			status:  http.StatusBadRequest,
		}
	}

	claimsSum := publish.ClaimsHash([]byte(got.Claims))
	forms := make([][]byte, 0, signedForms)

	claimsForm, err := publish.ClaimsMessage(got.Name, got.Version, sum, claimsSum)
	if err == nil {
		forms = append(forms, claimsForm)
	}

	legacy, err := publish.LegacyMessage(got.Name, got.Version, sum)
	if err == nil {
		forms = append(forms, legacy)
	}

	for _, text := range h.OwnerKeys {
		var key hybrid.PublicKey

		if key.UnmarshalText([]byte(text)) != nil {
			continue
		}

		for _, message := range forms {
			if hybrid.Verify(key, hybrid.ContextStatement, message, raw) == nil {
				return nil
			}
		}
	}

	return &refusal{
		code:    "BAD_SIGNATURE",
		message: "the signature matches no key registered by the owner",
		status:  http.StatusForbidden,
	}
}

func (got *Upload) inspect() (string, error) {
	zip, err := gzip.NewReader(bytes.NewReader(got.Archive))
	if err != nil {
		return "", errNotGzip
	}

	tarBytes, err := io.ReadAll(zip)
	if err != nil {
		return "", errNotGzip
	}

	sum, _, err := archive.Validate(bytes.NewReader(tarBytes), int64(len(tarBytes)))
	if err != nil {
		return "", errRefused
	}

	reader := tar.NewReader(bytes.NewReader(tarBytes))

	for {
		head, err := reader.Next()
		if err != nil {
			return "", errNoManif
		}

		if head.Name != "rattlery.json" {
			continue
		}

		raw, err := io.ReadAll(io.LimitReader(reader, manifest.MaxManifest+1))
		if err != nil {
			return "", errManifest
		}

		man, code := manifest.Parse(raw)
		if code != "" {
			return "", errManifest
		}

		got.Name, got.Version, got.Size = man.Name, man.Version, int64(len(tarBytes))

		return strings.TrimPrefix(sum, "sha256:"), nil
	}
}

func reply(resp http.ResponseWriter, denied *refusal, body any) {
	resp.Header().Set("Content-Type", "application/json")

	if denied != nil {
		resp.WriteHeader(denied.status)
		body = map[string]string{"error": denied.code, "message": denied.message}
	}

	_ = json.NewEncoder(resp).Encode(body) //nolint:errcheck,errchkjson // test hub
}
