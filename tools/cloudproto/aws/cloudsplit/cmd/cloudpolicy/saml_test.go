package main

import (
	"compress/flate"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/policy"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/beevik/etree"
	"github.com/crewjam/saml"
	dsig "github.com/russellhaering/goxmldsig"
)

const (
	testOrigin = "https://d1.cloudfront.net"
	testACS    = testOrigin + "/auth/saml/acs"
	testIssuer = "https://accounts.google.com/o/saml2?idpid=C01234567"
	testSSO    = "https://accounts.google.com/o/saml2/idp?idpid=C01234567"
	testSecret = "origin-verify-secret-32chars!!!!!"
)

type testIDP struct {
	metadata string
	signer   *dsig.SigningContext
}

func newTestIDP(t *testing.T) testIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := dsig.NewSigningContext(key, [][]byte{der})
	if err != nil {
		t.Fatal(err)
	}
	signer.IdAttribute = "ID"
	signer.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	if err := signer.SetSignatureMethod(dsig.RSASHA256SignatureMethod); err != nil {
		t.Fatal(err)
	}
	metadata := fmt.Sprintf(`<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="%s">
<IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
<KeyDescriptor use="signing"><KeyInfo xmlns="http://www.w3.org/2000/09/xmldsig#"><X509Data><X509Certificate>%s</X509Certificate></X509Data></KeyInfo></KeyDescriptor>
<SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="%s"/>
</IDPSSODescriptor></EntityDescriptor>`, testIssuer, base64.StdEncoding.EncodeToString(der), testSSO)
	return testIDP{metadata, signer}
}

func (idp testIDP) handler(t *testing.T) http.Handler {
	t.Helper()
	provider, err := newGoogleSAML(testOrigin, idp.metadata)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	auth, err := cloudauth.New(cloudauth.Config{
		Origin: testOrigin, Key: [32]byte{1}, Dir: dir + "/identity", SAML: provider,
		GitHubClientID: "github", GitHubClientSecret: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { auth.Close() })
	_, policyKey, _ := ed25519.GenerateKey(rand.Reader)
	manifestKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	gateKey, _ := ecdh.P256().GenerateKey(rand.Reader)
	server, err := policy.New(policy.Config{
		Origin: testOrigin, OriginVerifySecret: testSecret, Accounts: auth,
		Catalog: &s42Catalog{}, Access: s42Access{}, Assignments: store.NewMemoryAssignmentStore(),
		PolicyPriv: policyKey, ManifestPriv: manifestKey, GatePriv: gateKey,
		BundleDigest: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.NewPolicyStateStore(&okDynamo{}, "state")
	if err != nil {
		t.Fatal(err)
	}
	return newStateSyncGuard(state, dir, func(err error) { t.Errorf("sync: %v", err) }).Wrap(server)
}

func edgeRequest(path string, cookie *http.Cookie, form url.Values) *http.Request {
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req := httptest.NewRequest(method, "http://d1.cloudfront.net"+path, strings.NewReader(form.Encode()))
	req.Header.Set(wire.HeaderOriginVerify, testSecret)
	req.Header.Set("CloudFront-Forwarded-Proto", "https")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if form != nil {
		req.Header.Set("Origin", "https://accounts.google.com")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req
}

func serve(t *testing.T, h http.Handler, req *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s returned %d, want %d", req.Method, req.URL.Path, rec.Code, want)
	}
	if want >= 400 && rec.Header().Get("Set-Cookie") != "" {
		t.Fatal("cookie issued on denial")
	}
	return rec
}

type loginRequest struct {
	id, relay string
	cookie    *http.Cookie
}

func startLogin(t *testing.T, h http.Handler) loginRequest {
	t.Helper()
	rec := serve(t, h, edgeRequest("/auth/google", nil, nil), 303)
	loc, err := rec.Result().Location()
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	if !strings.HasPrefix(loc.String(), "https://accounts.google.com/o/saml2/idp?") || q.Get("idpid") != "C01234567" || q.Get("RelayState") == "" {
		t.Fatal("missing Google redirect or relay state")
	}
	z := flate.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(q.Get("SAMLRequest"))))
	defer z.Close()
	var req saml.AuthnRequest
	if err := xml.NewDecoder(z).Decode(&req); err != nil {
		t.Fatal(err)
	}
	if req.ID == "" || req.Issuer.Value != testOrigin || req.Destination != testSSO || req.AssertionConsumerServiceURL != testACS ||
		req.ProtocolBinding != saml.HTTPPostBinding || *req.NameIDPolicy.Format != string(saml.EmailAddressNameIDFormat) {
		t.Fatal("incorrect SAML request")
	}
	c := rec.Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteNoneMode || c.Path != "/" || !strings.HasPrefix(c.Name, "__Host-") {
		t.Fatal("unsafe cross-site flow cookie")
	}
	return loginRequest{req.ID, q.Get("RelayState"), c}
}

func (r loginRequest) form(response string) url.Values {
	return url.Values{"RelayState": {r.relay}, "SAMLResponse": {base64.StdEncoding.EncodeToString([]byte(response))}}
}

func (r loginRequest) responseXML() string {
	now := time.Now().UTC()
	return fmt.Sprintf(`<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="r%[1]s" InResponseTo="%[1]s" Destination="%[2]s" Version="2.0" IssueInstant="%[3]s">
<saml:Issuer>%[4]s</saml:Issuer>
<samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"/></samlp:Status>
<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="a%[1]s" IssueInstant="%[3]s" Version="2.0">
<saml:Issuer>%[4]s</saml:Issuer>
<saml:Subject>
<saml:NameID Format="urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress">User@AtomicObject.com</saml:NameID>
<saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer">
<saml:SubjectConfirmationData Recipient="%[2]s" InResponseTo="%[1]s" NotOnOrAfter="%[5]s"/>
</saml:SubjectConfirmation></saml:Subject>
<saml:Conditions NotBefore="%[6]s" NotOnOrAfter="%[5]s">
<saml:AudienceRestriction><saml:Audience>%[7]s</saml:Audience></saml:AudienceRestriction>
</saml:Conditions>
<saml:AuthnStatement AuthnInstant="%[3]s"><saml:AuthnContext><saml:AuthnContextClassRef>urn:oasis:names:tc:SAML:2.0:ac:classes:PasswordProtectedTransport</saml:AuthnContextClassRef></saml:AuthnContext></saml:AuthnStatement>
<saml:AttributeStatement><saml:Attribute Name="rhizomeSubject"><saml:AttributeValue>4780549b-1bfc-4bd3-8d8c-b5ecaa8ff826</saml:AttributeValue></saml:Attribute></saml:AttributeStatement>
</saml:Assertion></samlp:Response>`, r.id, testACS, now.Format(time.RFC3339), testIssuer, now.Add(5*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339), testOrigin)
}

func (idp testIDP) sign(t *testing.T, raw string, assertionOnly bool) string {
	t.Helper()
	doc := etree.NewDocument()
	if err := doc.ReadFromString(raw); err != nil {
		t.Fatal(err)
	}
	target := doc.Root()
	if assertionOnly {
		target = target.FindElement("./Assertion")
	}
	signed, err := idp.signer.SignEnveloped(target)
	if err != nil {
		t.Fatal(err)
	}
	if assertionOnly {
		doc.Root().RemoveChild(target)
		doc.Root().AddChild(signed)
	} else {
		doc.SetRoot(signed)
	}
	out, err := doc.WriteToString()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSAMLThroughPolicyEdge(t *testing.T) {
	idp := newTestIDP(t)
	h := idp.handler(t)
	r := startLogin(t, h)
	form := r.form(idp.sign(t, r.responseXML(), false))
	if len(form.Encode()) <= 4096 {
		t.Fatal("fixture must exceed legacy auth body cap")
	}
	post := func() *http.Request { return edgeRequest("/auth/saml/acs", r.cookie, form) }
	serve(t, h, edgeRequest("/api/me", r.cookie, nil), 401)
	serve(t, h, edgeRequest("/auth/google/callback?code=test&state="+r.relay, r.cookie, nil), 403)
	serve(t, h, edgeRequest("/auth/saml/acs", nil, form), 403)
	serve(t, h, edgeRequest("/auth/saml/acs", startLogin(t, h).cookie, form), 403)
	serve(t, h, edgeRequest("/auth/logout", r.cookie, form), 403)
	serve(t, h, edgeRequest("/auth/saml/acs?extra=1", r.cookie, form), 403)
	for name, change := range map[string]func(*http.Request){
		"unverified":       func(q *http.Request) { q.Header.Del(wire.HeaderOriginVerify) },
		"wrong host":       func(q *http.Request) { q.Host = "wrong.example" },
		"wrong origin":     func(q *http.Request) { q.Header.Set("Origin", "https://wrong.example") },
		"duplicate cookie": func(q *http.Request) { q.AddCookie(r.cookie) },
		"not form":         func(q *http.Request) { q.Header.Set("Content-Type", "text/plain") },
	} {
		t.Run(name, func(t *testing.T) {
			req := post()
			change(req)
			serve(t, h, req, 403)
		})
	}
	form.Add("RelayState", r.relay)
	serve(t, h, post(), 403)
	form.Set("RelayState", "invalid")
	serve(t, h, post(), 403)
	form.Set("RelayState", r.relay)
	rec := serve(t, h, post(), 303)
	c := rec.Result().Cookies()[0]
	if rec.Header().Get("Location") != "/" || c.Value == r.cookie.Value || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatal("did not rotate to a secure authenticated cookie")
	}
	serve(t, h, post(), 403)
	serve(t, h, edgeRequest("/api/me", r.cookie, nil), 401)
	me := serve(t, h, edgeRequest("/api/me", c, nil), 200)
	var profile struct {
		Email  string
		Linked bool
	}
	if json.Unmarshal(me.Body.Bytes(), &profile) != nil || profile.Email != "user@atomicobject.com" || profile.Linked {
		t.Fatalf("unexpected user profile: %s", me.Body)
	}
	serve(t, h, edgeRequest("/api/repositories", c, nil), 403)
	gh := serve(t, h, edgeRequest("/auth/github", c, nil), 303)
	if !strings.HasPrefix(gh.Header().Get("Location"), "https://github.com/login/oauth/authorize?") {
		t.Fatal("GitHub link missing")
	}
}

func TestSAMLRejectsInvalidResponses(t *testing.T) {
	idp := newTestIDP(t)
	h := idp.handler(t)
	other := newTestIDP(t)
	for _, tc := range []struct{ name, from, to string }{
		{"issuer", testIssuer, "https://other.example"},
		{"request", "InResponseTo=\"", "InResponseTo=\"wrong-"},
		{"confirmation request", testACS + `" InResponseTo="`, testACS + `" InResponseTo="wrong-`},
		{"recipient", "Recipient=\"", "Recipient=\"wrong-"},
		{"destination", "Destination=\"", "Destination=\"wrong-"},
		{"audience", ">" + testOrigin + "<", ">" + testOrigin + "/<"},
		{"missing stable id", "rhizomeSubject", "other"},
		{"email as stable id", "4780549b-1bfc-4bd3-8d8c-b5ecaa8ff826", "user@atomicobject.com"},
		{"ambiguous id", "</saml:Attribute>", "<saml:AttributeValue>4780549b-1bfc-4bd3-8d8c-b5ecaa8ff826</saml:AttributeValue></saml:Attribute>"},
		{"domain", "User@AtomicObject.com", "user@atomicobject.com.example"},
		{"malformed email", "User@AtomicObject.com", "user@other@atomicobject.com"},
		{"format", "emailAddress", "persistent"},
		{"expired", "NotOnOrAfter=\"", "NotOnOrAfter=\"2000-01-01T00:00:00Z\" old=\""},
		{"future", "NotBefore=\"", "NotBefore=\"2099-01-01T00:00:00Z\" old=\""},
		{"status", "status:Success", "status:Responder"},
		{"unsolicited", "", ""},
		{"unsigned", "", ""},
		{"assertion only", "", ""},
		{"wrong key", "", ""},
		{"tampered", "", ""},
		{"oversize", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startLogin(t, h)
			raw := r.responseXML()
			var response string
			switch tc.name {
			case "unsolicited":
				response = idp.sign(t, strings.ReplaceAll(raw, ` InResponseTo="`+r.id+`"`, ""), false)
			case "unsigned":
				response = raw
			case "assertion only":
				response = idp.sign(t, raw, true)
			case "wrong key":
				response = other.sign(t, raw, false)
			case "tampered":
				response = strings.Replace(idp.sign(t, raw, false), "User@", "Other@", 1)
			case "oversize":
				response = idp.sign(t, strings.Replace(raw, "<saml:Subject>", strings.Repeat(" ", 130<<10)+"<saml:Subject>", 1), false)
			default:
				if !strings.Contains(raw, tc.from) {
					t.Fatal("invalid fixture")
				}
				response = idp.sign(t, strings.Replace(raw, tc.from, tc.to, 1), false)
			}
			serve(t, h, edgeRequest("/auth/saml/acs", r.cookie, r.form(response)), 403)
			serve(t, h, edgeRequest("/api/me", r.cookie, nil), 401)
			if tc.name != "oversize" {
				serve(t, h, edgeRequest("/auth/saml/acs", r.cookie, r.form(idp.sign(t, raw, false))), 403)
			}
		})
	}
}

func TestSAMLConcurrentReplay(t *testing.T) {
	idp := newTestIDP(t)
	h := idp.handler(t)
	r := startLogin(t, h)
	form := r.form(idp.sign(t, r.responseXML(), false))
	codes := make(chan int, 2)
	for range 2 {
		go func() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, edgeRequest("/auth/saml/acs", r.cookie, form))
			codes <- rec.Code
		}()
	}
	first, second := <-codes, <-codes
	if !(first == 303 && second == 403 || first == 403 && second == 303) {
		t.Fatalf("concurrent responses returned %d and %d", first, second)
	}

	next := startLogin(t, h)
	reused := strings.Replace(next.responseXML(), `ID="a`+next.id+`"`, `ID="a`+r.id+`"`, 1)
	serve(t, h, edgeRequest("/auth/saml/acs", next.cookie, next.form(idp.sign(t, reused, false))), 403)
}

func TestSAMLSubjectSurvivesRenameButNotEmailReassignment(t *testing.T) {
	idp := newTestIDP(t)
	g, err := newGoogleSAML(testOrigin, idp.metadata)
	if err != nil {
		t.Fatal(err)
	}
	login := func(request, old, replacement string) string {
		raw := loginRequest{id: request}.responseXML()
		xml := strings.Replace(raw, old, replacement, 1)
		session, err := g.Verify(request, base64.StdEncoding.EncodeToString([]byte(idp.sign(t, xml, false))))
		if err != nil {
			t.Fatal(err)
		}
		return session.Subject
	}
	original := login("req1", "User@", "User@")
	renamed := login("req2", "User@", "Renamed@")
	reassigned := login("req3", "4780549b", "ca75aa81")
	if original != renamed || original == reassigned {
		t.Fatal("GitHub link identity must follow the signed Workspace identifier")
	}
}
