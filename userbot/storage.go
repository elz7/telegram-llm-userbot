package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/cockroachdb/pebble"
	"go.etcd.io/bbolt"
	"go.uber.org/zap"
)

type StorageManager struct {
	PeerDB  *pebble.DB
	StateDB *bbolt.DB
}

func NewStorageManager(dir string) (*StorageManager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	peers, err := pebble.Open(filepath.Join(dir, "peers"), &pebble.Options{Logger: zap.NewNop().Sugar()})
	if err != nil {
		return nil, err
	}
	state, err := bbolt.Open(filepath.Join(dir, "state.db"), 0o600, nil)
	if err != nil {
		peers.Close()
		return nil, err
	}
	return &StorageManager{PeerDB: peers, StateDB: state}, nil
}

func (s *StorageManager) Close() error {
	return errors.Join(s.PeerDB.Close(), s.StateDB.Close())
}
