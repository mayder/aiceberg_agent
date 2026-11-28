package main

import (
	"context"
	"log"
	"os"

	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func main() {
	if len(os.Args) != 1 {
		log.Fatal("the PHP runtime collector accepts no arguments")
	}
	if err := packageinventory.WritePHPRuntimeSnapshot(context.Background()); err != nil {
		log.Fatal(err)
	}
}
