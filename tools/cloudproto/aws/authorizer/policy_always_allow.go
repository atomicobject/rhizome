//go:build cloudproto_always_allow

package main

import "context"

type alwaysAllowEvaluator struct{}

func newRuntimeEvaluator(context.Context) (evaluator, error) {
	return alwaysAllowEvaluator{}, nil
}

func (alwaysAllowEvaluator) Decide(context.Context, Request) (bool, error) {
	return true, nil
}
