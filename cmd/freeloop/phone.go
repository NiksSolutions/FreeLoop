package main

import (
	"context"
	"embed"
	"io/fs"
	"log"

	"github.com/FinanceNik/Freeloop/frontend"
	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/remote"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// phone runs the phone server (GUI-052), for which the app goes on while the user is away
// (awake.go).
type phone struct{ srv *remote.Server }

func startPhone(ctx context.Context, eng *engine.Engine, dataDir string, keys secrets.Store) *phone {
	// A build made without the phone app serves an empty folder.
	var files fs.FS = embed.FS{}
	if sub, err := fs.Sub(frontend.Assets(), "phone"); err == nil {
		files = sub
	} else {
		log.Printf("freeloop: phone app: %v", err)
	}
	p := &phone{srv: remote.New(eng, dataDir, keys, files)}
	go p.srv.Run(ctx)
	return p
}

// on says the phone server is listening, so the app must not quit with its window.
func (p *phone) on() bool { return p != nil && p.srv.Status().Listening }
