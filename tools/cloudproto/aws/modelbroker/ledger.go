package modelbroker

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	inputOverhead      = 4096
	challengeTTLBuffer = 300
	approvalTTL        = 2500 * time.Millisecond
	maxApprovalWindow  = 3 * time.Second
	clientWaitTimeout  = 5 * time.Second
	brokerWaitTimeout  = 4 * time.Second
	pollInitialBackoff = 25 * time.Millisecond
	pollMaxBackoff     = 250 * time.Millisecond
)

// Standard pricing in microdollars. Reserve one token per serialized byte,
// plus framing headroom and the entire output allowance including reasoning.
func reserveCost(bytes int) int64 {
	return int64(2*(bytes+inputOverhead) + 10*maxOutput)
}

type brokerStore interface {
	PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	TransactWriteItems(context.Context, *dynamodb.TransactWriteItemsInput, ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
}

type authorityStore interface {
	GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
}

func fingerprint(values ...any) string {
	data, _ := json.Marshal(values)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func challengeKey(nonce []byte) string {
	return "challenge/" + hex.EncodeToString(nonce)
}

func validHex32(s string) bool {
	if len(s) != 64 {
		return false
	}
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == s && !bytes.Equal(b, make([]byte, 32))
}

func maxApprovalUntilMs(now time.Time, grantExpires int64) int64 {
	return min(now.UnixMilli()+maxApprovalWindow.Milliseconds(), grantExpires*1000)
}

func approvalUntilMs(now time.Time, grantExpires int64) int64 {
	return min(now.UnixMilli()+approvalTTL.Milliseconds(), grantExpires*1000)
}

func sleepBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextBackoff(cur, max time.Duration) time.Duration {
	if cur <= 0 {
		return pollInitialBackoff
	}
	next := cur * 2
	if next > max {
		return max
	}
	return next
}

type attributes = map[string]types.AttributeValue

func number(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}
func str(s string) types.AttributeValue { return &types.AttributeValueMemberS{Value: s} }

func stringAttr(item attributes, name string) (string, bool) {
	v, ok := item[name].(*types.AttributeValueMemberS)
	if !ok {
		return "", false
	}
	return v.Value, true
}

func boolAttr(item attributes, name string) (bool, bool) {
	v, ok := item[name].(*types.AttributeValueMemberBOOL)
	if !ok {
		return false, false
	}
	return v.Value, true
}

func int64Attr(item attributes, name string) (int64, bool) {
	v, ok := item[name].(*types.AttributeValueMemberN)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(v.Value, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (b *Broker) issueChallenge(ctx context.Context, g grant, digest [32]byte) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", denied
	}
	challengeHex := hex.EncodeToString(raw[:])
	out, err := b.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: &b.authority,
		Item: attributes{
			"pk":          str(challengeKey(g.Nonce)),
			"grantDigest": str(hex.EncodeToString(digest[:])),
			"challenge":   str(challengeHex),
			"purgeAt":     number(g.Expires + challengeTTLBuffer),
		},
		ConditionExpression: aws.String("attribute_not_exists(pk)"),
	})
	if err != nil || out == nil {
		return "", denied
	}
	return challengeHex, nil
}

func (b *Broker) waitApproval(ctx context.Context, g grant, digest [32]byte, challengeHex string) (int64, error) {
	remaining := b.waitTimeout()
	if untilExpiry := time.Unix(g.Expires, 0).Sub(b.clock()); untilExpiry < remaining {
		remaining = untilExpiry
	}
	if remaining <= 0 {
		return 0, denied
	}
	waitCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()

	pk := challengeKey(g.Nonce)
	digestHex := hex.EncodeToString(digest[:])
	backoff, maxBackoff := b.pollBounds()

	for {
		if waitCtx.Err() != nil || !g.valid(b.clock(), b.alias) {
			return 0, denied
		}
		out, err := b.db.GetItem(waitCtx, &dynamodb.GetItemInput{
			TableName:      &b.authority,
			Key:            attributes{"pk": str(pk)},
			ConsistentRead: aws.Bool(true),
		})
		if err != nil || out == nil || len(out.Item) == 0 {
			return 0, denied
		}
		gotDigest, okDigest := stringAttr(out.Item, "grantDigest")
		gotChallenge, okChallenge := stringAttr(out.Item, "challenge")
		if !okDigest || !okChallenge ||
			subtle.ConstantTimeCompare([]byte(gotDigest), []byte(digestHex)) != 1 ||
			subtle.ConstantTimeCompare([]byte(gotChallenge), []byte(challengeHex)) != 1 {
			return 0, denied
		}
		_, hasApproved := out.Item["approved"]
		_, hasUntil := out.Item["approvedUntilMs"]
		if hasApproved || hasUntil {
			approved, okApproved := boolAttr(out.Item, "approved")
			untilMs, okUntil := int64Attr(out.Item, "approvedUntilMs")
			now := b.clock()
			nowMs := now.UnixMilli()
			maxUntil := maxApprovalUntilMs(now, g.Expires)
			if !hasApproved || !hasUntil || !okApproved || !approved || !okUntil || untilMs <= nowMs || untilMs > maxUntil {
				return 0, denied
			}
			return untilMs, nil
		}
		if !sleepBackoff(waitCtx, backoff) {
			return 0, denied
		}
		backoff = nextBackoff(backoff, maxBackoff)
	}
}

func (b *Broker) reserve(ctx context.Context, g grant, digest [32]byte, challengeHex string, cost int64) error {
	if cost > b.subjectLimit || cost > b.globalLimit || (b.particleLimit > 0 && cost > b.particleLimit) {
		return denied
	}
	if b.particleRateLimit > 0 && b.rateWindowSeconds <= 0 {
		return denied
	}
	now := b.clock()
	if !g.valid(now, b.alias) {
		return denied
	}
	nowMs := now.UnixMilli()
	maxUntil := maxApprovalUntilMs(now, g.Expires)
	if maxUntil <= nowMs {
		return denied
	}
	table := aws.String(b.ledger)
	items := []types.TransactWriteItem{
		{Delete: &types.Delete{
			TableName: &b.authority,
			Key:       attributes{"pk": str(challengeKey(g.Nonce))},
			ConditionExpression: aws.String(
				"attribute_exists(pk) AND grantDigest = :digest AND challenge = :challenge AND approved = :yes AND approvedUntilMs > :now AND approvedUntilMs <= :maxUntil",
			),
			ExpressionAttributeValues: attributes{
				":digest":    str(hex.EncodeToString(digest[:])),
				":challenge": str(challengeHex),
				":yes":       &types.AttributeValueMemberBOOL{Value: true},
				":now":       number(nowMs),
				":maxUntil":  number(maxUntil),
			},
		}},
		{Put: &types.Put{
			TableName:           table,
			Item:                attributes{"pk": str("nonce/" + hex.EncodeToString(g.Nonce)), "purgeAt": number(g.Expires + 86400)},
			ConditionExpression: aws.String("attribute_not_exists(pk)"),
		}},
		{Update: &types.Update{
			TableName:                 table,
			Key:                       attributes{"pk": str("global")},
			UpdateExpression:          aws.String("ADD spentMicros :cost"),
			ConditionExpression:       aws.String("attribute_not_exists(pk) OR (spentMicros >= :zero AND spentMicros <= :remaining)"),
			ExpressionAttributeValues: attributes{":cost": number(cost), ":remaining": number(b.globalLimit - cost), ":zero": number(0)},
		}},
		{Update: &types.Update{
			TableName:                 table,
			Key:                       attributes{"pk": str("user/" + fingerprint(g.Turn.Subject))},
			UpdateExpression:          aws.String("ADD spentMicros :cost"),
			ConditionExpression:       aws.String("attribute_not_exists(pk) OR (spentMicros >= :zero AND spentMicros <= :remaining)"),
			ExpressionAttributeValues: attributes{":cost": number(cost), ":remaining": number(b.subjectLimit - cost), ":zero": number(0)},
		}},
	}
	if b.particleLimit > 0 {
		items = append(items, types.TransactWriteItem{Update: &types.Update{
			TableName:                 table,
			Key:                       attributes{"pk": str("particle/" + fingerprint(g.Turn.Vault))},
			UpdateExpression:          aws.String("ADD spentMicros :cost"),
			ConditionExpression:       aws.String("attribute_not_exists(pk) OR (spentMicros >= :zero AND spentMicros <= :remaining)"),
			ExpressionAttributeValues: attributes{":cost": number(cost), ":remaining": number(b.particleLimit - cost), ":zero": number(0)},
		}})
	}
	if b.particleRateLimit > 0 {
		windowBucket := now.Unix() / b.rateWindowSeconds
		windowPurgeAt := (windowBucket + 2) * b.rateWindowSeconds
		items = append(items, types.TransactWriteItem{Update: &types.Update{
			TableName:           table,
			Key:                 attributes{"pk": str("rate/" + fingerprint(g.Turn.Vault) + "/" + strconv.FormatInt(windowBucket, 10))},
			UpdateExpression:    aws.String("ADD callCount :one SET purgeAt = :purgeAt"),
			ConditionExpression: aws.String("attribute_not_exists(pk) OR (callCount >= :zero AND callCount <= :maxBefore)"),
			ExpressionAttributeValues: attributes{
				":one":       number(1),
				":maxBefore": number(b.particleRateLimit - 1),
				":zero":      number(0),
				":purgeAt":   number(windowPurgeAt),
			},
		}})
	}
	result, err := b.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	if err != nil || result == nil {
		return denied
	}
	return nil
}
