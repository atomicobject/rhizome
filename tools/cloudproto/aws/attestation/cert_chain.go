package attestation

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/asn1"
	"time"
)

var (
	oidBasicConstraints     = asn1.ObjectIdentifier{2, 5, 29, 19}
	oidKeyUsage             = asn1.ObjectIdentifier{2, 5, 29, 15}
	oidSubjectKeyIdentifier = asn1.ObjectIdentifier{2, 5, 29, 14}
)

func hasCertExtension(cert *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(oid) {
			return true
		}
	}
	return false
}

func verifyCertChain(
	leafDER []byte,
	cabundleDER [][]byte,
	rootCert *x509.Certificate,
	now, docTime time.Time,
) (*ecdsa.PublicKey, error) {
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return nil, newAttestationErrorf("invalid leaf X.509 certificate: %v", err)
	}
	bundle := make([]*x509.Certificate, len(cabundleDER))
	for i, entry := range cabundleDER {
		cert, err := x509.ParseCertificate(entry)
		if err != nil {
			return nil, newAttestationErrorf("invalid cabundle[%d] X.509 certificate: %v", i, err)
		}
		bundle[i] = cert
	}

	if !bytes.Equal(bundle[0].Raw, rootCert.Raw) {
		return nil, newAttestationError("cabundle root does not match pinned root certificate")
	}
	if !bytes.Equal(rootCert.RawIssuer, rootCert.RawSubject) {
		return nil, newAttestationError("pinned root self-signature invalid: issuer does not match subject")
	}
	if err := rootCert.CheckSignatureFrom(rootCert); err != nil {
		return nil, newAttestationErrorf("pinned root self-signature invalid: %v", err)
	}

	// Nitro cabundle is [root, interm_1, ..., interm_N]; reverse intermediates for leaf-to-root checks.
	chain := make([]*x509.Certificate, 0, len(bundle)+1)
	chain = append(chain, leaf)
	for i := len(bundle) - 1; i >= 1; i-- {
		chain = append(chain, bundle[i])
	}
	chain = append(chain, rootCert)

	seen := make(map[string]struct{}, len(chain))
	for _, cert := range chain {
		rawKey := string(cert.Raw)
		if _, dup := seen[rawKey]; dup {
			return nil, newAttestationError("certificate chain contains duplicate certificates")
		}
		seen[rawKey] = struct{}{}

		for _, ext := range cert.Extensions {
			if ext.Critical && !ext.Id.Equal(oidBasicConstraints) && !ext.Id.Equal(oidKeyUsage) {
				return nil, newAttestationErrorf("unsupported critical certificate extension: %s", ext.Id.String())
			}
		}
		if now.Before(cert.NotBefore) || now.After(cert.NotAfter) ||
			docTime.Before(cert.NotBefore) || docTime.After(cert.NotAfter) {
			return nil, newAttestationError("certificate is outside validity period")
		}
	}

	if hasCertExtension(leaf, oidBasicConstraints) && leaf.IsCA {
		return nil, newAttestationError("leaf certificate must not be a CA")
	}
	if !hasCertExtension(leaf, oidKeyUsage) {
		return nil, newAttestationError("leaf certificate missing KeyUsage extension")
	}
	if leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
		leaf.KeyUsage&x509.KeyUsageCertSign != 0 ||
		leaf.KeyUsage&x509.KeyUsageCRLSign != 0 {
		return nil, newAttestationError("leaf certificate KeyUsage must allow only digitalSignature for signing")
	}
	leafPub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || leafPub.Curve != elliptic.P384() {
		return nil, newAttestationError("leaf certificate public key must be EC P-384")
	}

	for idx := 1; idx < len(chain); idx++ {
		ca := chain[idx]
		if !hasCertExtension(ca, oidBasicConstraints) {
			return nil, newAttestationError("CA certificate missing BasicConstraints")
		}
		if !ca.IsCA {
			return nil, newAttestationError("intermediate or root certificate is not a CA")
		}
		intermediatesBelow := idx - 1
		hasPathLen := ca.MaxPathLen > 0 || (ca.MaxPathLen == 0 && ca.MaxPathLenZero)
		if hasPathLen && intermediatesBelow > ca.MaxPathLen {
			return nil, newAttestationError("certificate chain exceeds BasicConstraints pathLenConstraint")
		}
		if !hasCertExtension(ca, oidKeyUsage) {
			return nil, newAttestationError("CA certificate missing KeyUsage")
		}
		if ca.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, newAttestationError("CA certificate missing keyCertSign KeyUsage")
		}
	}

	for idx := 0; idx < len(chain)-1; idx++ {
		child := chain[idx]
		issuer := chain[idx+1]
		if !bytes.Equal(child.RawIssuer, issuer.RawSubject) {
			return nil, newAttestationErrorf("certificate chain link %d invalid: issuer subject mismatch", idx)
		}
		if err := child.CheckSignatureFrom(issuer); err != nil {
			return nil, newAttestationErrorf("certificate chain link %d invalid: %v", idx, err)
		}
		if len(child.AuthorityKeyId) > 0 {
			if !hasCertExtension(issuer, oidSubjectKeyIdentifier) || len(issuer.SubjectKeyId) == 0 {
				return nil, newAttestationError("issuer missing SubjectKeyIdentifier required by child AKI")
			}
			if !bytes.Equal(child.AuthorityKeyId, issuer.SubjectKeyId) {
				return nil, newAttestationError("certificate AKI does not match issuer SKI")
			}
		}
	}
	return leafPub, nil
}
