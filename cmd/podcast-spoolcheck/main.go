// Command podcast-spoolcheck is the host proof's feeds side: it serves one
// audio file from a local test server, hands it to a running podcast-decode
// through the spool exactly as podcast-feeds does (the same SpoolEngine), and
// prints what came back. It talks to no platform and uses no operator key; the
// enclosure server is loopback, which the guarded client of the real feeds
// process refuses by design, so the engine here is given a plain client.
// Used by the podcast worker host proof script (scripts/proofs); not part of the service.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastworker"
)

func main() {
	spool := flag.String("spool-dir", "", "the spool directory")
	audio := flag.String("audio", "", "the audio file to transcribe")
	wait := flag.Duration("timeout", 10*time.Minute, "how long to wait for the decoder")
	listen := flag.String("listen", "", "comma separated host:port list: listen on each (accept and close) for --for, and do nothing else (the proof's connection targets)")
	forDur := flag.Duration("for", time.Minute, "with --listen: how long")
	flag.Parse()
	if *listen != "" {
		for _, addr := range strings.Split(*listen, ",") {
			ln, err := net.Listen("tcp", strings.TrimSpace(addr))
			if err != nil {
				log.Fatal(err)
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}()
		}
		time.Sleep(*forDur)
		return
	}
	if *spool == "" || *audio == "" {
		log.Fatal("needs --spool-dir and --audio")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/a.mp3", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, *audio) })
	go func() { _ = http.Serve(ln, mux) }()
	e := &podcastworker.SpoolEngine{Dir: podcastworker.SpoolDirs{Root: *spool}, HTTP: http.DefaultClient, MinFreeBytes: -1, JobTimeout: *wait, Poll: 500 * time.Millisecond, Logf: log.Printf}
	ctx, cancel := context.WithTimeout(context.Background(), *wait)
	defer cancel()
	res, err := e.Transcribe(ctx, fmt.Sprintf("http://%s/a.mp3", ln.Addr()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "transcribe: %v\n", err)
		os.Exit(1)
	}
	out, _ := json.Marshal(map[string]any{"segments": len(res.Segments), "words": len(res.Words), "seconds": res.Seconds, "file_seconds": res.FileSeconds, "track_bytes": len(res.Track), "engine": e.Engine()})
	fmt.Println(string(out))
}
