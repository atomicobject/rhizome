// Command nitrostream runs on a prepared Direct host.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool/internal/stream"
)

func main() {
	run := flag.String("run", "", "Direct run ID")
	listen := flag.String("listen", "", "private IP:port")
	ca := flag.String("ca", "", "controller CA PEM")
	cert := flag.String("cert", "", "host certificate PEM")
	key := flag.String("key", "", "host private key PEM")
	flag.Parse()
	if _, err := direct.ValidateRunID(*run); err != nil {
		log.Fatal(err)
	}
	addr, err := stream.Address(*listen)
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := stream.TLS(*ca, *cert, *key)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err = stream.Serve(ctx, cfg, addr, *run); err != nil {
		log.Fatal(err)
	}
}
