// Command guild-web serves the desktop app's UI in an ordinary browser, for
// working on the UI on any platform without building the Wails window:
//
//	cd apps/windows/frontend && npm run build
//	go run ./cmd/guild-web -dist frontend/dist
//
// It prints the address to open, token included.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/nickreck/guild/apps/windows/bridge"
)

func main() {
	dist := flag.String("dist", "frontend/dist", "the built UI")
	extra := flag.String("origin", "", "an extra origin allowed to call the bridge (the Vite dev server, e.g. http://localhost:5173)")
	flag.Parse()
	opt := bridge.Options{Assets: os.DirFS(*dist), Notify: func(t, b string) error { log.Printf("notify: %s: %s", t, b); return nil }}
	if *extra != "" {
		opt.Origins = []string{*extra}
	}
	b, err := bridge.Start(opt)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s/?token=%s\n", b.URL, b.Token)
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c
	_ = b.Close()
}
