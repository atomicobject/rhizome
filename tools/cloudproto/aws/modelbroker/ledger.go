package modelbroker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const inputOverhead = 4096

// Standard pricing in microdollars. Reserve one token per serialized byte,
// plus framing headroom and the entire output allowance including reasoning.
func reserveCost(bytes int) int64 {
	return int64(2*(bytes+inputOverhead) + 10*maxOutput)
}

type transactions interface {
	TransactWriteItems(context.Context, *dynamodb.TransactWriteItemsInput, ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
}

func fingerprint(values ...any) string {
	data, _ := json.Marshal(values)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// AuthorityBindings returns the pk and binding strings for the trusted
// lifecycle writer. Ask never creates or refreshes authority.
func AuthorityBindings(t modelcall.Turn) map[string]string {
	return map[string]string{
		"subject/" + fingerprint(t.Subject):          fingerprint(t.Epoch),
		"session/" + fingerprint(t.Session, t.Vault): fingerprint(t.Subject, t.Epoch, t.RepoID),
		"lease/" + fingerprint(t.Vault):              fingerprint(t.RepoID, t.Revision, t.Generation, t.Lease, t.GuestKey),
	}
}

type attributes = map[string]types.AttributeValue

func number(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}
func str(s string) types.AttributeValue { return &types.AttributeValueMemberS{Value: s} }

func (b *Broker) reserve(ctx context.Context, g grant, cost int64) error {
	if cost > b.subjectLimit || cost > b.globalLimit {
		return denied
	}
	table := aws.String(b.ledger)
	items := make([]types.TransactWriteItem, 0, 6)
	for pk, binding := range AuthorityBindings(g.Turn) {
		items = append(items, types.TransactWriteItem{ConditionCheck: &types.ConditionCheck{
			TableName: &b.authority, Key: attributes{"pk": str(pk)},
			ConditionExpression:       aws.String("bindingHash = :hash AND allowed = :yes AND validUntil >= :expiry"),
			ExpressionAttributeValues: attributes{":hash": str(binding), ":yes": &types.AttributeValueMemberBOOL{Value: true}, ":expiry": number(g.Expires)},
		}})
	}
	items = append(items, types.TransactWriteItem{Put: &types.Put{
		TableName: table, Item: attributes{"pk": str("nonce/" + hex.EncodeToString(g.Nonce)), "purgeAt": number(g.Expires + 86400)},
		ConditionExpression: aws.String("attribute_not_exists(pk)"),
	}})
	for pk, limit := range map[string]int64{"global": b.globalLimit, "user/" + fingerprint(g.Turn.Subject): b.subjectLimit} {
		items = append(items, types.TransactWriteItem{Update: &types.Update{
			TableName: table, Key: attributes{"pk": str(pk)},
			UpdateExpression:          aws.String("ADD spentMicros :cost"),
			ConditionExpression:       aws.String("attribute_not_exists(pk) OR (spentMicros >= :zero AND spentMicros <= :remaining)"),
			ExpressionAttributeValues: attributes{":cost": number(cost), ":remaining": number(limit - cost), ":zero": number(0)},
		}})
	}
	result, err := b.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	if err != nil || result == nil {
		return denied
	}
	return nil
}
