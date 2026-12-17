package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"

	guard "github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets"
)

func main() {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(guard.Region))
	if err != nil {
		log.Fatalf("load aws config: %v", err)
	}
	clients, err := guard.NewClientsFromConfig(cfg)
	if err != nil {
		log.Fatalf("init aws clients: %v", err)
	}
	lambda.Start(makeHandler(guard.LambdaEnvFromOS, clients))
}

func makeHandler(
	envProvider func() guard.LambdaEnv,
	clients guard.Clients,
	opts ...guard.Option,
) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		res, err := guard.HandleLambdaEvent(ctx, envProvider(), raw, clients, opts...)
		if err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		return res, nil
	}
}
