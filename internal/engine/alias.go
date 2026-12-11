package engine

import "github.com/iD024/ship/internal/record"

type recordLog = record.Log

func recordOpen(dir, item string) (*record.Log, error) { return record.Open(dir, item) }

func errStale() error { return record.ErrStaleWriter }
