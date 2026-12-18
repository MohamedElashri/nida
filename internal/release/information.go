package release

import (
	"bytes"
	"crypto/x509"
	_ "embed"
	"html/template"
	"strings"
)

const InformationPath = "trust.html"

//go:embed information.html
var informationHTML string

var informationTemplate = template.Must(template.New(InformationPath).Parse(informationHTML))

func (s *Signer) InformationURL() string {
	return s.site + InformationPath
}

func (s *Signer) InformationPage() ([]byte, error) {
	publicKey, err := x509.MarshalPKIXPublicKey(s.key.Public())
	if err != nil {
		return nil, err
	}
	data := struct {
		Site, Revision, Fingerprint, VerifyCommand, Manifest, Signature string
	}{
		Site:        s.site,
		Revision:    s.revision,
		Fingerprint: sha256Hex(publicKey),
		// Quote the URL as one POSIX shell argument before HTML escaping.
		VerifyCommand: "nida verify --key publisher.pub.pem '" + strings.ReplaceAll(s.site, "'", "'\"'\"'") + "'",
		Manifest:      ManifestPath,
		Signature:     SignaturePath,
	}
	var page bytes.Buffer
	if err := informationTemplate.Execute(&page, data); err != nil {
		return nil, err
	}
	return page.Bytes(), nil
}
