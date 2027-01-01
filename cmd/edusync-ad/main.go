// Command edusync-ad is the EduSync AD desktop application (Wails v3).
//
// The interface is entirely served by internal/ui (HTML + HTMX) and
// embedded in the binary: no external file, no JavaScript dependency
// to install (ROADMAP_GO_MIGRATION.md §3).
//
// The Go ⇄ JS calls (Wails services) are deliberately missing from the starter
// kit: server rendering covers the scope of Phase 0. They will be added
// with "wails3 generate bindings" as soon as the modules of Phase 1
// need them.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/estemobs/EduSync-AD/internal/ui"
)

// version is set at build time:
//
//	go build -ldflags "-X main.version=0.1.0" ./cmd/edusync-ad
var version = "dev"

func main() {
	serveur, err := ui.New(ui.Options{Version: version})
	if err != nil {
		log.Fatalf("EduSync AD: %v", err)
	}
	defer func() {
		if err := serveur.Close(); err != nil {
			log.Printf("EduSync AD: fermeture du journal: %v", err)
		}
	}()

	app := application.New(application.Options{
		Name:        "EduSync AD",
		Description: "Gestion du cycle de vie des comptes Active Directory",
		Assets: application.AssetOptions{
			Handler: http.HandlerFunc(serveur.ServeHTTP),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     fmt.Sprintf("EduSync AD %s", version),
		Width:     1180,
		Height:    780,
		MinWidth:  940,
		MinHeight: 620,
		URL:       "/",
	})

	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "EduSync AD: %v\n", err)
		os.Exit(1)
	}
}
