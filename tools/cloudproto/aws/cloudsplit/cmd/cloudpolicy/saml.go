package main

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
)

type googleSAML struct {
	sp saml.ServiceProvider
}

var (
	errMetadata    = errors.New("missing or invalid Google Workspace RHIZOME_CLOUD_SAML_METADATA_XML")
	errResponse    = errors.New("invalid Google Workspace SAML response")
	workspaceID    = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	workspaceEmail = regexp.MustCompile(`^[a-zA-Z0-9_'+%-]+(\.[a-zA-Z0-9_'+%-]+)*@(?i:atomicobject\.com)$`)
	googleIssuer   = regexp.MustCompile(`^https://accounts\.google\.com/o/saml2\?idpid=([a-zA-Z0-9_-]+)$`)
)

func newGoogleSAML(origin, metadata string) (*googleSAML, error) {
	if _, err := wire.NewEdgeGuard(origin, ""); err != nil {
		return nil, err
	}
	idp, err := samlsp.ParseMetadata([]byte(metadata))
	if err != nil || len(idp.IDPSSODescriptors) != 1 {
		return nil, errMetadata
	}
	acs, err := url.Parse(origin + cloudauth.SAMLACS)
	if err != nil {
		return nil, err
	}
	g := &googleSAML{sp: saml.ServiceProvider{
		EntityID: origin, AcsURL: *acs, IDPMetadata: idp,
		AuthnNameIDFormat:    saml.EmailAddressNameIDFormat,
		RejectSHA1Signatures: true, RejectExpiredIDPMetadata: true, RejectUnknownConditions: true,
		ReplayCache:       samlsp.NewMemoryReplayCache(8192),
		ValidateRequestID: signedResponseForRequest,
	}}
	issuer := googleIssuer.FindStringSubmatch(idp.EntityID)
	if issuer == nil || g.sp.GetSSOBindingLocation(saml.HTTPRedirectBinding) != "https://accounts.google.com/o/saml2/idp?idpid="+issuer[1] {
		return nil, errMetadata
	}
	now := time.Now()
	role := idp.IDPSSODescriptors[0]
	if (!idp.ValidUntil.IsZero() && !now.Before(idp.ValidUntil)) ||
		(role.ValidUntil != nil && !now.Before(*role.ValidUntil)) || !hasSigningCert(role, now) {
		return nil, errMetadata
	}
	return g, nil
}

func hasSigningCert(role saml.IDPSSODescriptor, now time.Time) bool {
	valid := false
	for _, key := range role.KeyDescriptors {
		if key.Use != "" && key.Use != "signing" {
			continue
		}
		for _, cert := range key.KeyInfo.X509Data.X509Certificates {
			der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(cert.Data), ""))
			if err != nil {
				return false
			}
			c, err := x509.ParseCertificate(der)
			if err != nil {
				return false
			}
			if !now.Before(c.NotBefore) && now.Before(c.NotAfter) {
				valid = true
			}
		}
	}
	return valid
}

// ParseXMLResponse verifies any response signature before this hook. Its default
// also accepts an unsigned envelope containing a signed assertion.
func signedResponseForRequest(r saml.Response, ids []string) error {
	if r.Signature == nil || r.Signature.NamespaceURI() != "http://www.w3.org/2000/09/xmldsig#" ||
		r.Issuer == nil || r.ID == "" || len(ids) != 1 || ids[0] == "" || r.InResponseTo != ids[0] {
		return errResponse
	}
	return nil
}

func (g *googleSAML) Issuer() string { return g.sp.IDPMetadata.EntityID }

func (g *googleSAML) Start(relayState string) (string, string, error) {
	req, err := g.sp.MakeAuthenticationRequest(g.sp.GetSSOBindingLocation(saml.HTTPRedirectBinding), saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return "", "", err
	}
	location, err := req.Redirect(relayState, &g.sp)
	if err != nil {
		return "", "", err
	}
	return location.String(), req.ID, nil
}

func (g *googleSAML) Verify(requestID, response string) (cloudauth.Session, error) {
	raw, err := base64.StdEncoding.DecodeString(response)
	if err != nil {
		return cloudauth.Session{}, errResponse
	}
	a, err := g.sp.ParseXMLResponse(raw, []string{requestID}, g.sp.AcsURL)
	if err != nil || a.Subject.NameID == nil || a.Subject.NameID.Format != string(saml.EmailAddressNameIDFormat) ||
		!workspaceEmail.MatchString(a.Subject.NameID.Value) {
		return cloudauth.Session{}, errResponse
	}
	// The library permits clock skew on both deadlines. Require a current
	// Google bearer confirmation and a bounded assertion at consumption.
	now := time.Now()
	if len(a.Subject.SubjectConfirmations) != 1 || !now.Before(a.Subject.SubjectConfirmations[0].SubjectConfirmationData.NotOnOrAfter) ||
		now.Before(a.Conditions.NotBefore) || !now.Before(a.Conditions.NotOnOrAfter) {
		return cloudauth.Session{}, errResponse
	}
	email := strings.ToLower(a.Subject.NameID.Value)
	id := ""
	for _, statement := range a.AttributeStatements {
		for _, attr := range statement.Attributes {
			if attr.Name != "rhizomeSubject" {
				continue
			}
			if id != "" || len(attr.Values) != 1 || attr.Values[0].Nil || !workspaceID.MatchString(attr.Values[0].Value) {
				return cloudauth.Session{}, errResponse
			}
			id = strings.ToLower(attr.Values[0].Value)
		}
	}
	if id == "" {
		return cloudauth.Session{}, errResponse
	}
	subject := sha256.Sum256([]byte(g.Issuer() + "\x00" + id))
	expires := now.Add(time.Hour)
	for _, statement := range a.AuthnStatements {
		if limit := statement.SessionNotOnOrAfter; limit != nil && limit.Before(expires) {
			expires = *limit
		}
	}
	if !now.Before(expires) {
		return cloudauth.Session{}, errResponse
	}
	return cloudauth.Session{
		Subject: "saml:" + base64.RawURLEncoding.EncodeToString(subject[:]), Email: email, Expires: expires,
	}, nil
}
