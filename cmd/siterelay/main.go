// Command siterelay is the home seam of the multi-host design (station N2).
//
//	siterelay relay   -site-id ID -key-file PEM -home-ip IP
//	    on a site that is not home: listen on 127.0.0.1 at the five guest-facing
//	    ports and forward to home over the tunnel, signed with the site key.
//	siterelay ingress -bind IP
//	    on home: listen on the tunnel address and forward verified calls to the
//	    home services. Reads CHOIR_PG_CONTROL_DSN (and the pg credential) for
//	    the sites table.
//	siterelay key-id PUBLIC-KEY-PEM
//	    print the host key id the sites row for that site must hold.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"database/sql"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: siterelay relay|ingress|key-id ...")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "relay":
		err = runRelay(ctx, os.Args[2:])
	case "ingress":
		err = runIngress(ctx, os.Args[2:])
	case "key-id":
		err = runKeyID(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Fatalf("siterelay: %v", err)
	}
}

func runRelay(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("relay", flag.ExitOnError)
	site := fs.String("site-id", "", "this site's id")
	keyFile := fs.String("key-file", "", "the site's Ed25519 private key (PEM)")
	homeIP := fs.String("home-ip", "", "home's tunnel address")
	listen := fs.String("listen", "127.0.0.1", "listen address (only 127.0.0.1 is accepted)")
	_ = fs.Parse(args)
	if *site == "" || *keyFile == "" || *homeIP == "" {
		return fmt.Errorf("relay needs -site-id, -key-file and -home-ip")
	}
	raw, err := os.ReadFile(*keyFile)
	if err != nil {
		return err
	}
	key, err := siterelay.ParsePrivateKeyPEM(raw)
	if err != nil {
		return err
	}
	return siterelay.RelayAll{
		ListenIP: *listen, HomeIP: *homeIP,
		Signer: siterelay.Signer{SiteID: strings.TrimSpace(*site), Key: key},
	}.Serve(ctx)
}

func runIngress(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ingress", flag.ExitOnError)
	bind := fs.String("bind", "", "home's tunnel address")
	subnet := fs.String("subnet", "", "the tunnel's subnet; -bind must be inside it")
	backend := fs.String("backend", "127.0.0.1", "host of the home services")
	ttl := fs.Duration("registry-ttl", 5*time.Second, "how long a sites row is remembered")
	_ = fs.Parse(args)
	dsn := strings.TrimSpace(os.Getenv("CHOIR_PG_CONTROL_DSN"))
	if dsn == "" {
		return fmt.Errorf("ingress needs CHOIR_PG_CONTROL_DSN: without the sites table it cannot tell an active site from any other")
	}
	dsn, err := dbcred.ApplyPGDSN(dsn)
	if err != nil {
		return err
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	db.SetConnMaxLifetime(30 * time.Minute)
	reg := &siterelay.CachedRegistry{Inner: siterelay.SQLRegistry{DB: db}, TTL: *ttl}
	return siterelay.IngressAll{BindIP: *bind, Subnet: *subnet, Backend: *backend, Registry: reg}.Serve(ctx)
}

func runKeyID(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("key-id needs the public key file")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	id, err := siterelay.KeyIDFromPublicPEM(raw)
	if err != nil {
		return err
	}
	fmt.Println(id)
	return nil
}
