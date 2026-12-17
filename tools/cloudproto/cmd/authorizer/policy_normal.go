//go:build !cloudproto_always_allow

package main

var syntheticGrants = map[decisionInput]bool{
	{subject: "u1", vault: "alpha", operation: "search"}: true,
	{subject: "u1", vault: "alpha", operation: "read"}:   true,
	{subject: "u2", vault: "beta", operation: "search"}:  true,
	{subject: "u2", vault: "beta", operation: "read"}:    true,
	{subject: "u3", vault: "alpha", operation: "search"}: true,
}

func evaluateDecision(in decisionInput) bool {
	return syntheticGrants[in]
}
