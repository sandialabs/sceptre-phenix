package vncrecording

import (
	"context"
	"fmt"
	"sync"
)

type transferKey struct {
	host string
	file string
}

type transferGate struct {
	turn chan struct{}
	refs int
}

//nolint:gochecknoglobals // process-wide coordination of minimega transfers
var transferGates = struct {
	sync.Mutex
	gates map[transferKey]*transferGate
}{gates: make(map[transferKey]*transferGate)}

// acquireTransfer serializes checks, transfers and verification by host and file.
// Waiting callers can cancel without disrupting the current owner.
func acquireTransfer(ctx context.Context, host, full string) (func(), error) {
	key := transferKey{host: host, file: full}

	transferGates.Lock()
	gate := transferGates.gates[key]
	if gate == nil {
		gate = &transferGate{turn: make(chan struct{}, 1)}
		transferGates.gates[key] = gate
	}
	gate.refs++
	transferGates.Unlock()

	releaseRef := func() {
		transferGates.Lock()
		defer transferGates.Unlock()
		gate.refs--
		if gate.refs == 0 {
			delete(transferGates.gates, key)
		}
	}

	select {
	case gate.turn <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate.turn
			releaseRef()

			return nil, fmt.Errorf("waiting for transfer of %s: %w", full, err)
		}

		return func() {
			<-gate.turn
			releaseRef()
		}, nil
	case <-ctx.Done():
		releaseRef()

		return nil, fmt.Errorf("waiting for transfer of %s: %w", full, ctx.Err())
	}
}
