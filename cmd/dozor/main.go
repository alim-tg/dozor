package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/alim-tg/dozor/internal/conf"
	"github.com/alim-tg/dozor/internal/node"
	"github.com/alim-tg/dozor/internal/server"
	"github.com/alim-tg/dozor/internal/store"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: dozor server -config dozor.yaml | dozor node | dozor demo [-listen :8090] | dozor login -config dozor.yaml | dozor version")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch os.Args[1] {
	case "server":
		fs := flag.NewFlagSet("server", flag.ExitOnError)
		path := fs.String("config", "dozor.yaml", "config file")
		fs.Parse(os.Args[2:])
		cfg, err := conf.Load(*path)
		if err != nil {
			log.Fatalf("config: %v", err)
		}
		s, err := server.New(cfg, version)
		if err != nil {
			log.Fatalf("server: %v", err)
		}
		if err := s.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "node":
		n := node.New(node.ConfigFromEnv(version))
		if err := n.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "login":
		fs := flag.NewFlagSet("login", flag.ExitOnError)
		path := fs.String("config", "/etc/dozor/dozor.yaml", "config file")
		fs.Parse(os.Args[2:])
		cfg, err := conf.Load(*path)
		if err != nil {
			log.Fatalf("config: %v", err)
		}
		db, err := store.Open(filepath.Join(cfg.Data, "dozor.db"))
		if err != nil {
			log.Fatal(err)
		}
		b := make([]byte, 24)
		rand.Read(b)
		token := hex.EncodeToString(b)
		if _, err := db.Exec(`insert into login_tokens(token, expires) values(?,?)`, token, time.Now().Add(10*time.Minute).UnixMilli()); err != nil {
			log.Fatal(err)
		}
		fmt.Println(cfg.PublicURL + "/auth?t=" + token)
	case "demo":
		fs := flag.NewFlagSet("demo", flag.ExitOnError)
		listen := fs.String("listen", ":8090", "listen address")
		fs.Parse(os.Args[2:])
		s, err := server.NewDemo(*listen, version)
		if err != nil {
			log.Fatalf("demo: %v", err)
		}
		if err := s.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "version":
		fmt.Println(version)
	default:
		fmt.Println("unknown command", os.Args[1])
		os.Exit(2)
	}
}
