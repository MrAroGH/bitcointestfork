package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

func main() {
	magnet := flag.String("magnet", "", "Magnet URI to download")
	torrentPath := flag.String("torrent", "", ".torrent file path to download")
	outDir := flag.String("out", "./downloads", "Output directory for files")
	seed := flag.Bool("seed", false, "Continue seeding after download")
	flag.Parse()

	if *magnet == "" && *torrentPath == "" {
		log.Fatal("provide either -magnet or -torrent")
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatalf("creating output dir: %v", err)
	}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = *outDir
	cfg.Seed = *seed
	cfg.NoDHT = false
	cfg.NoUpload = false
	cfg.DisableIPv6 = false
	cfg.ListenPort = 0

	// simple health endpoint
	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintln(w, "ok")
		})
		_ = http.ListenAndServe(":8080", mux)
	}()

	client, err := torrent.NewClient(cfg)
	if err != nil {
		log.Fatalf("creating client: %v", err)
	}
	defer client.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	var t *torrent.Torrent
	if *magnet != "" {
		if !strings.HasPrefix(*magnet, "magnet:") {
			log.Fatal("-magnet must be a magnet: URI")
		}
		t, err = client.AddMagnet(*magnet)
		if err != nil {
			log.Fatalf("adding magnet: %v", err)
		}
		<-t.GotInfo()
	} else {
		mi, err := metainfo.LoadFromFile(*torrentPath)
		if err != nil {
			log.Fatalf("loading torrent: %v", err)
		}
		t, err = client.AddTorrent(mi)
		if err != nil {
			log.Fatalf("adding torrent: %v", err)
		}
	}

	t.DownloadAll()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	prevStats := t.Stats()
	prevTime := time.Now()

	for {
		select {
		case <-ctx.Done():
			log.Println("stopping...")
			return
		case <-ticker.C:
			now := time.Now()
			stats := t.Stats()
			completed := t.BytesCompleted()
			total := t.Length()
			pct := 0.0
			if total > 0 {
				pct = float64(completed) / float64(total) * 100
			}

			dt := now.Sub(prevTime).Seconds()
			var downRate, upRate float64
			if dt > 0 {
				downBytes := float64(stats.BytesReadUsefulData.Int64() - prevStats.BytesReadUsefulData.Int64())
				upBytes := float64(stats.BytesWrittenData.Int64() - prevStats.BytesWrittenData.Int64())
				downRate = downBytes / dt
				upRate = upBytes / dt
			}

			log.Printf("%s: %.1f%%, down %.2f MiB/s, up %.2f MiB/s, peers %d (seeds %d)",
				t.Name(), pct, downRate/1024/1024, upRate/1024/1024, stats.ActivePeers, stats.ConnectedSeeders)

			prevStats = stats
			prevTime = now

			if completed == total && !*seed {
				log.Println("download complete")
				return
			}
		}
	}
}

