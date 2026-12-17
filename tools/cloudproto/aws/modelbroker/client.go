// Package modelbroker implements the trusted issuer client and private Lambda.
package modelbroker

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

type Invoker interface {
	Invoke(context.Context, *lambda.InvokeInput, ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

type client struct {
	alias  string
	signer crypto.Signer
	issuer ed25519.PublicKey
	lambda Invoker
}

func NewClient(alias string, signer crypto.Signer, invoker Invoker) (modelcall.Client, error) {
	if !aliasPattern.MatchString(alias) || signer == nil || invoker == nil {
		return nil, denied
	}
	if key, ok := signer.(ed25519.PrivateKey); ok && len(key) != ed25519.PrivateKeySize {
		return nil, denied
	}
	issuer, ok := signer.Public().(ed25519.PublicKey)
	if !ok || !validKey(issuer) {
		return nil, denied
	}
	return &client{alias, signer, issuer, invoker}, nil
}

func (c *client) Ask(ctx context.Context, t modelcall.Turn, sign modelcall.SignGuest, authorize func(context.Context) error) (string, error) {
	if sign == nil || authorize == nil || ctx.Err() != nil {
		return "", denied
	}
	now := time.Now()
	g := grant{c.alias, now.Unix(), now.Unix() + lifetime, make([]byte, 32), t}
	if !g.valid(now, c.alias) || authorize(ctx) != nil {
		return "", denied
	}
	rand.Read(g.Nonce)
	digest := g.digest(payload(t))
	guest, err := sign(ctx, digest)
	if err != nil || !ed25519.Verify(t.GuestKey, append([]byte(guestDomain), digest[:]...), guest) ||
		authorize(ctx) != nil || !g.valid(time.Now(), c.alias) {
		return "", denied
	}
	sig, err := c.signer.Sign(rand.Reader, append([]byte(issuerDomain), digest[:]...), crypto.Hash(0))
	e := envelope{g, sig, guest}
	if err != nil || !e.verify(c.issuer, digest) {
		return "", denied
	}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) > maxEnvelope {
		return "", denied
	}
	result, err := c.lambda.Invoke(ctx, &lambda.InvokeInput{
		FunctionName: aws.String(c.alias), InvocationType: types.InvocationTypeRequestResponse, Payload: raw,
	}, func(o *lambda.Options) { o.RetryMaxAttempts = 1 })
	var answer string
	if err != nil || result == nil || result.StatusCode != 200 || result.FunctionError != nil ||
		len(result.Payload) > 6*maxAnswer+2 || !canonical(result.Payload, &answer) || !validText(answer) ||
		authorize(ctx) != nil || ctx.Err() != nil {
		return "", denied
	}
	return answer, nil
}
