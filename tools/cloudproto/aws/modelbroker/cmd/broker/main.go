package main

import (
	"context"
	"os"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/modelbroker"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
)

func main() {
	cfg, err := config.LoadDefaultConfig(context.Background(), config.WithRetryMaxAttempts(1))
	if err != nil {
		os.Exit(1)
	}
	broker, err := modelbroker.NewBroker(cfg, os.Getenv)
	if err != nil {
		os.Exit(1)
	}
	lambda.StartWithOptions(broker.Handle, lambda.WithSetEscapeHTML(true))
}
