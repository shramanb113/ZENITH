// The dashboard over a database a Go program has open.
//
//	go run ./examples/dashboard     (Ctrl+C stops it)
//
// The same dashboard over your collections is "zenith ui" on the command line,
// zenith.ui() in Python and ui() in Node.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/shramanb113/ZENITH/pkg/zenithui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	db, err := zenith.Open(":memory:")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.AddDir(ctx, "examples/sample-docs"); err != nil {
		return err
	}

	ui, err := zenithui.Start(zenithui.Options{Databases: map[string]*zenith.DB{"handbook": db}})
	if err != nil {
		return err
	}
	defer ui.Close()
	// The URL holds a secret made for this run: do not log or share it.
	fmt.Println("open", ui.URL)
	<-ctx.Done()
	return nil
}
