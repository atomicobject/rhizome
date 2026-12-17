package identity

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

const (
	upperChars  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	lowerChars  = "abcdefghijklmnopqrstuvwxyz"
	digitChars  = "0123456789"
	symbolChars = "!@#$%^&*()-_=+"
)

func generateEphemeralPassword() ([]byte, error) {
	alphabet := upperChars + lowerChars + digitChars + symbolChars
	buf := make([]byte, 0, 28)
	for _, set := range []string{upperChars, lowerChars, digitChars, symbolChars} {
		b, err := randChar(set)
		if err != nil {
			return nil, err
		}
		buf = append(buf, b)
	}
	for range 24 {
		b, err := randChar(alphabet)
		if err != nil {
			return nil, err
		}
		buf = append(buf, b)
	}
	for i := len(buf) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			zeroBytes(buf)
			return nil, err
		}
		j := int(n.Int64())
		buf[i], buf[j] = buf[j], buf[i]
	}
	return buf, nil
}

func randChar(set string) (byte, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
	if err != nil {
		return 0, err
	}
	return set[n.Int64()], nil
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func b64URLDecode(segment string) ([]byte, error) {
	if segment == "" {
		return nil, errors.New("empty segment")
	}
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(segment, "="))
}

func decodeJSONMap(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, errors.New("not a JSON object")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing JSON data")
	}
	return obj, nil
}

func decodeJWTClaims(token string) (map[string]any, error) {
	if token == "" {
		return nil, permErr("access token missing")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, permErr("malformed access token")
	}
	headerBytes, err := b64URLDecode(parts[0])
	if err != nil {
		return nil, permErr("malformed access token")
	}
	payloadBytes, err := b64URLDecode(parts[1])
	if err != nil {
		return nil, permErr("malformed access token")
	}
	if _, err := decodeJSONMap(headerBytes); err != nil {
		return nil, permErr("malformed access token")
	}
	claims, err := decodeJSONMap(payloadBytes)
	if err != nil {
		return nil, permErr("malformed access token")
	}
	return claims, nil
}

func verifyAccessTokenBinding(token, userPoolID, clientID, cognitoSub, username, region string, now time.Time) error {
	claims, err := decodeJWTClaims(token)
	if err != nil {
		return err
	}
	if s, ok := claims["token_use"].(string); !ok || s != "access" {
		return permErr("token is not a Cognito access token")
	}
	if s, ok := claims["sub"].(string); !ok || s != cognitoSub {
		return permErr("access token subject mismatch")
	}
	if s, ok := claims["client_id"].(string); !ok || s != clientID {
		return permErr("access token client mismatch")
	}
	if s, ok := claims["username"].(string); !ok || s != username {
		return permErr("access token username mismatch")
	}
	iss, ok := claims["iss"].(string)
	if !ok {
		return permErr("access token issuer missing")
	}
	if region != "" {
		if iss != "https://cognito-idp."+region+".amazonaws.com/"+userPoolID {
			return permErr("access token issuer mismatch")
		}
	} else {
		match := cognitoIssuerRe.FindStringSubmatch(iss)
		if match == nil || match[1] != userPoolID {
			return permErr("access token issuer mismatch")
		}
	}

	expNum, ok := claims["exp"].(json.Number)
	if !ok {
		return permErr("access token expired")
	}
	expVal, err := strconv.ParseFloat(expNum.String(), 64)
	if err != nil || math.IsNaN(expVal) || math.IsInf(expVal, 0) {
		return permErr("access token expired")
	}
	if expVal <= float64(now.UnixNano())/1e9 {
		return permErr("access token expired")
	}
	return nil
}

func regionFromARN(arn string) string {
	parts := strings.Split(arn, ":")
	if len(parts) >= 4 && parts[3] != "" {
		return parts[3]
	}
	return ""
}

func extractCognitoSub(attrs []cognitotypes.AttributeType) (string, error) {
	for _, attr := range attrs {
		if aws.ToString(attr.Name) == "sub" {
			sub := aws.ToString(attr.Value)
			if principalPartRe.MatchString(sub) {
				return sub, nil
			}
		}
	}
	return "", errors.New("Cognito user response missing valid sub attribute")
}
