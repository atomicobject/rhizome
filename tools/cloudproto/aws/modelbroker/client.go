// Package modelbroker implements the trusted issuer client and private Lambda.
package modelbroker

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

type Invoker interface {
	Invoke(context.Context, *lambda.InvokeInput, ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

type client struct {
	alias     string
	signer    crypto.Signer
	issuer    ed25519.PublicKey
	lambda    Invoker
	authority string
	db        authorityStore
	now       func() time.Time
	wait      time.Duration
	pollMin   time.Duration
	pollMax   time.Duration
}

func NewClient(alias string, signer crypto.Signer, invoker Invoker, authorityTable string, db *dynamodb.Client) (modelcall.Client, error) {
	if db == nil {
		return nil, denied
	}
	return newClient(alias, signer, invoker, authorityTable, db)
}

func newClient(alias string, signer crypto.Signer, invoker Invoker, authorityTable string, db authorityStore) (*client, error) {
	if !aliasPattern.MatchString(alias) || signer == nil || invoker == nil || !tableName.MatchString(authorityTable) || db == nil {
		return nil, denied
	}
	if key, ok := signer.(ed25519.PrivateKey); ok && len(key) != ed25519.PrivateKeySize {
		return nil, denied
	}
	issuer, ok := signer.Public().(ed25519.PublicKey)
	if !ok || !validKey(issuer) {
		return nil, denied
	}
	return &client{
		alias:     alias,
		signer:    signer,
		issuer:    issuer,
		lambda:    invoker,
		authority: authorityTable,
		db:        db,
		now:       time.Now,
		wait:      clientWaitTimeout,
		pollMin:   pollInitialBackoff,
		pollMax:   pollMaxBackoff,
	}, nil
}

func (c *client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *client) waitTimeout() time.Duration {
	if c.wait > 0 {
		return c.wait
	}
	return clientWaitTimeout
}

func (c *client) pollBounds() (time.Duration, time.Duration) {
	minD, maxD := c.pollMin, c.pollMax
	if minD <= 0 {
		minD = pollInitialBackoff
	}
	if maxD < minD {
		maxD = max(minD, pollMaxBackoff)
	}
	return minD, maxD
}

func (c *client) approveChallenge(pollCtx, commitCtx context.Context, g grant, digest [32]byte, authorize func(context.Context) error) error {
	pk := challengeKey(g.Nonce)
	wantDigest := hex.EncodeToString(digest[:])
	backoff, maxBackoff := c.pollBounds()

	for {
		if pollCtx.Err() != nil || !g.valid(c.clock(), c.alias) {
			return denied
		}
		out, err := c.db.GetItem(pollCtx, &dynamodb.GetItemInput{
			TableName:      &c.authority,
			Key:            attributes{"pk": str(pk)},
			ConsistentRead: aws.Bool(true),
		})
		if err != nil {
			return denied
		}
		if out == nil || len(out.Item) == 0 {
			if !sleepBackoff(pollCtx, backoff) {
				return denied
			}
			backoff = nextBackoff(backoff, maxBackoff)
			continue
		}
		gotDigest, okDigest := stringAttr(out.Item, "grantDigest")
		gotChallenge, okChallenge := stringAttr(out.Item, "challenge")
		_, hasApproved := out.Item["approved"]
		_, hasUntil := out.Item["approvedUntilMs"]
		if !okDigest || !okChallenge || hasApproved || hasUntil ||
			subtle.ConstantTimeCompare([]byte(gotDigest), []byte(wantDigest)) != 1 ||
			!validHex32(gotChallenge) {
			return denied
		}
		if !g.valid(c.clock(), c.alias) || authorize(pollCtx) != nil || pollCtx.Err() != nil {
			return denied
		}
		now := c.clock()
		if !g.valid(now, c.alias) {
			return denied
		}
		until := approvalUntilMs(now, g.Expires)
		if until <= now.UnixMilli() {
			return denied
		}
		_, err = c.db.UpdateItem(commitCtx, &dynamodb.UpdateItemInput{
			TableName:        &c.authority,
			Key:              attributes{"pk": str(pk)},
			UpdateExpression: aws.String("SET approved = :yes, approvedUntilMs = :until"),
			ConditionExpression: aws.String(
				"attribute_exists(pk) AND grantDigest = :digest AND challenge = :challenge AND attribute_not_exists(approved) AND attribute_not_exists(approvedUntilMs)",
			),
			ExpressionAttributeValues: attributes{
				":yes":       &ddbtypes.AttributeValueMemberBOOL{Value: true},
				":until":     number(until),
				":digest":    str(wantDigest),
				":challenge": str(gotChallenge),
			},
		})
		if err != nil {
			return denied
		}
		return nil
	}
}

func (c *client) Ask(ctx context.Context, t modelcall.Turn, sign modelcall.SignGuest, authorize func(context.Context) error) (string, error) {
	if sign == nil || authorize == nil || ctx.Err() != nil {
		return "", denied
	}
	now := c.clock()
	g := grant{c.alias, now.Unix(), now.Unix() + lifetime, make([]byte, 32), t}
	if !g.valid(now, c.alias) || authorize(ctx) != nil {
		return "", denied
	}
	if _, err := rand.Read(g.Nonce); err != nil {
		return "", denied
	}
	digest := g.digest(payload(t))
	guest, err := sign(ctx, digest)
	if err != nil || !ed25519.Verify(t.GuestKey, append([]byte(guestDomain), digest[:]...), guest) ||
		authorize(ctx) != nil || !g.valid(c.clock(), c.alias) {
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

	remaining := c.waitTimeout()
	if untilExpiry := time.Unix(g.Expires, 0).Sub(c.clock()); untilExpiry < remaining {
		remaining = untilExpiry
	}
	if remaining <= 0 {
		return "", denied
	}

	callCtx, cancelCall := context.WithCancel(ctx)
	defer cancelCall()
	waitCtx, cancelWait := context.WithTimeout(callCtx, remaining)
	defer cancelWait()
	pollCtx, cancelPoll := context.WithCancel(waitCtx)
	defer cancelPoll()

	approveDone := make(chan error, 1)
	go func() {
		err := c.approveChallenge(pollCtx, waitCtx, g, digest, authorize)
		if err != nil {
			cancelCall()
		}
		approveDone <- err
	}()

	result, err := c.lambda.Invoke(callCtx, &lambda.InvokeInput{
		FunctionName: aws.String(c.alias), InvocationType: types.InvocationTypeRequestResponse, Payload: raw,
	}, func(o *lambda.Options) { o.RetryMaxAttempts = 1 })
	if err != nil || result == nil || result.StatusCode != 200 || result.FunctionError != nil {
		cancelCall()
		<-approveDone
		return "", denied
	}

	cancelPoll()
	approveErr := <-approveDone

	var answer string
	if approveErr != nil ||
		len(result.Payload) > 6*maxAnswer+2 || !canonical(result.Payload, &answer) || !validText(answer) ||
		authorize(ctx) != nil || ctx.Err() != nil {
		return "", denied
	}
	return answer, nil
}
