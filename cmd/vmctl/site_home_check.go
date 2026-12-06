package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// siteHomeCheckTimeout bounds the whole look at the database (the open, the
// ping, the read): a site with a database outage must still start.
const siteHomeCheckTimeout = 5 * time.Second

// siteRoleHomeCheck refuses a vmctl started in the site role whose own id is
// the database's home. Any error reading it (an outage, a timeout, no home row)
// is not a refusal: it is logged and the site starts.
func siteRoleHomeCheck(ctx context.Context, store *placement.Store, siteID string, logf func(string, ...any)) error {
	home, err := store.HomeSite(ctx)
	if err != nil {
		logf("vmctl: could not read the home site from the control database (%v): starting as site %s without that check", err, siteID)
		return nil
	}
	if home == siteID {
		return fmt.Errorf("this vmctl is started as a SITE (VMCTL_ROLE=site) but the control database says %s is the home. Start it with VMCTL_ROLE=home; or, if home is moving, run `vmctl adopt-home %s <new-home>` first (services stopped) and swap the hosts' roles", siteID, siteID)
	}
	return nil
}

// refuseSiteThatIsHome opens the control database for a few seconds and applies
// siteRoleHomeCheck. It returns an error only when the database says this site
// is home.
func refuseSiteThatIsHome(dsn, siteID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), siteHomeCheckTimeout)
	defer cancel()
	dsn, err := dbcred.ApplyPGDSN(strings.TrimSpace(dsn))
	if err != nil {
		log.Printf("vmctl: could not read the home site from the control database (credential: %v): starting as a site without that check", err)
		return nil
	}
	type opened struct {
		store *placement.Store
		close func()
		err   error
	}
	ch := make(chan opened, 1)
	go func() {
		db, err := dbx.OpenPostgres(dsn, dbx.PGOptions{MaxOpenConns: 1, MaxIdleConns: 1})
		if err != nil {
			ch <- opened{err: err}
			return
		}
		ch <- opened{store: placement.NewControlStore(db), close: func() { _ = db.Close() }}
	}()
	select {
	case o := <-ch:
		if o.err != nil {
			log.Printf("vmctl: could not read the home site from the control database (%v): starting as a site without that check", o.err)
			return nil
		}
		defer o.close()
		return siteRoleHomeCheck(ctx, o.store, siteID, log.Printf)
	case <-ctx.Done():
		log.Printf("vmctl: could not read the home site from the control database (timed out): starting as a site without that check")
		go func() { // close whatever the open yields late
			if o := <-ch; o.close != nil {
				o.close()
			}
		}()
		return nil
	}
}
