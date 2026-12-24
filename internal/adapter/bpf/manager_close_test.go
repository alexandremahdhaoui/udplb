//go:build unit

/*
 * Copyright 2026 Alexandre Mahdhaoui
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package bpfadapter_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alexandremahdhaoui/ebpfstruct/pkg/fakebpfstruct"
	bpfadapter "github.com/alexandremahdhaoui/udplb/internal/adapter/bpf"
	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/alexandremahdhaoui/udplb/internal/util"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func startManager(t *testing.T) bpfadapter.DataStructureManager {
	t.Helper()
	backends := fakebpfstruct.NewArray[bpfadapter.BackendSpec]()
	lookupTable := fakebpfstruct.NewArray[uint32]()
	assignments := fakebpfstruct.NewFIFO[bpfadapter.Assignment]()
	sessions := fakebpfstruct.NewMap[uuid.UUID, uint32]()
	backends.DISABLE_EXPECTOR()
	lookupTable.DISABLE_EXPECTOR()
	assignments.DISABLE_EXPECTOR()
	sessions.DISABLE_EXPECTOR()

	manager := bpfadapter.NewDataStructureManager(
		bpfadapter.Objects{
			BackendList:    backends,
			LookupTable:    lookupTable,
			AssignmentFIFO: assignments,
			SessionMap:     sessions,
		},
		util.NewWatcherMux[types.Assignment](1, util.NewDispatchFuncWithTimeout[types.Assignment](time.Second)),
	)
	require.NoError(t, manager.Run(context.Background()))
	return manager
}

func writesOf(manager bpfadapter.DataStructureManager) map[string]func() error {
	return map[string]func() error{
		"SetObjects": func() error {
			return manager.SetObjects([]types.Backend{}, []uint32{0}, map[uuid.UUID]uint32{})
		},
		"BatchUpdateSession": func() error {
			return manager.BatchUpdateSession(map[uuid.UUID]uint32{uuid.New(): 0})
		},
		"BatchDeleteSession": func() error {
			return manager.BatchDeleteSession(uuid.New())
		},
	}
}

func TestAWriteAfterTheManagerClosedIsRefused(t *testing.T) {
	manager := startManager(t)
	require.NoError(t, manager.Close())
	for name, write := range writesOf(manager) {
		t.Run(name, func(t *testing.T) {
			require.NotPanics(t, func() {
				require.ErrorIs(t, write(), bpfadapter.ErrDSManagerIsShuttingDown)
			})
		})
	}
}

func TestTheManagerCanCloseWhileWritesArrive(t *testing.T) {
	for range 200 {
		manager := startManager(t)
		started := make(chan struct{}, 16)
		var writers sync.WaitGroup
		for _, write := range writesOf(manager) {
			for range 4 {
				writers.Add(1)
				go func() {
					defer writers.Done()
					for {
						err := write()
						select {
						case started <- struct{}{}:
						default:
						}
						if err != nil {
							require.ErrorIs(t, err, bpfadapter.ErrDSManagerIsShuttingDown)
							return
						}
					}
				}()
			}
		}
		<-started
		require.NoError(t, manager.Close())
		writers.Wait()
	}
}
