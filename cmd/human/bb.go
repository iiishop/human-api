package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iiishop/human-api/internal/channels/bb"
	"github.com/iiishop/human-api/internal/core"
	"github.com/iiishop/human-api/internal/store"
)

func database(path string) (string, error) {
	if path == "" {
		base, e := os.UserConfigDir()
		if e != nil {
			return "", e
		}
		dir := filepath.Join(base, "human-api")
		if e = os.MkdirAll(dir, 0700); e != nil {
			return "", e
		}
		path = filepath.Join(dir, "human.db")
	}
	return filepath.Abs(path)
}

func configureBB(s *store.Store, reg core.ChannelRegistry, path, public string) error {
	all, e := s.Channels()
	if e != nil {
		return e
	}
	if os.Getenv("HUMAN_BB_MODE") == "" {
		if all["bb"].Type == "bb" {
			return s.Configure("bb", core.Config{Type: "bb"})
		}
		return nil
	}
	if old := all["bb"]; old.Type != "" && old.Type != "bb" {
		return core.Conflict
	}
	a, e := bb.New(s, path+".downloads", public)
	if e != nil {
		return e
	}
	reg[a.Name()] = a
	cfg := a.Config()
	if old := all[a.Name()]; old.Fields["scope"] == cfg.Fields["scope"] {
		cfg.Enabled = old.Enabled
	}
	return s.Configure(a.Name(), cfg)
}

func testBB(ctx context.Context, path string) error {
	path, e := database(path)
	if e != nil {
		return e
	}
	s, e := store.Open(path)
	if e != nil {
		return e
	}
	defer s.Close()
	a, e := bb.New(s, path+".downloads", "")
	if e != nil {
		return errors.New("invalid BB environment configuration")
	}
	if e = a.Test(ctx); e != nil {
		return fmt.Errorf("BB test failed (%T)", e)
	}
	fmt.Println(`{"channel":"bb","sent":true}`)
	return nil
}
