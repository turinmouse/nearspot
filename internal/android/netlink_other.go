//go:build !linux

package android

import "context"

func WatchNetwork(ctx context.Context, out chan<- struct{}) { <-ctx.Done() }
