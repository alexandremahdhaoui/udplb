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
package controller

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alexandremahdhaoui/ebpfstruct/pkg/fakebpfstruct"
	bpfadapter "github.com/alexandremahdhaoui/udplb/internal/adapter/bpf"
	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/alexandremahdhaoui/udplb/internal/util"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type loadBalancer struct {
	t           *testing.T
	controller  *Controller
	health      chan types.BackendStatusEntry
	backends    *fakebpfstruct.Array[bpfadapter.BackendSpec]
	lookupTable *fakebpfstruct.Array[uint32]
	sessions    *fakebpfstruct.Map[uuid.UUID, uint32]
	assignments *fakebpfstruct.FIFO[bpfadapter.Assignment]
}

func startLoadBalancer(t *testing.T, backendCount int) *loadBalancer {
	t.Helper()

	var config types.Config
	for i := range backendCount {
		config.Backends = append(config.Backends, types.BackendConfig{
			Enabled: true,
			IP:      fmt.Sprintf("10.0.0.%d", i+1),
			MAC:     "aa:bb:cc:dd:ee:ff",
			Port:    8080,
		})
	}
	backends, err := buildBackends(config)
	require.NoError(t, err)

	lb := &loadBalancer{
		t:           t,
		health:      make(chan types.BackendStatusEntry),
		backends:    fakebpfstruct.NewArray[bpfadapter.BackendSpec](),
		lookupTable: fakebpfstruct.NewArray[uint32](),
		sessions:    fakebpfstruct.NewMap[uuid.UUID, uint32](),
		assignments: fakebpfstruct.NewFIFO[bpfadapter.Assignment](),
	}
	lb.backends.DISABLE_EXPECTOR()
	lb.lookupTable.DISABLE_EXPECTOR()
	lb.sessions.DISABLE_EXPECTOR()
	lb.assignments.DISABLE_EXPECTOR()

	manager := bpfadapter.NewDataStructureManager(
		bpfadapter.Objects{
			BackendList:    lb.backends,
			LookupTable:    lb.lookupTable,
			AssignmentFIFO: lb.assignments,
			SessionMap:     lb.sessions,
		},
		util.NewWatcherMux[types.Assignment](
			100,
			util.NewDispatchFuncWithTimeout[types.Assignment](time.Second),
		),
	)
	ctx, cancel := context.WithCancel(context.Background())
	require.NoError(t, manager.Run(ctx))
	t.Cleanup(func() {
		cancel()
		require.NoError(t, manager.Close())
	})

	lb.controller = &Controller{
		backends:        backends,
		lookupTableSize: computeLookupTableSize(len(backends)),
		bpfMgr:          manager,
		sessionMap:      make(map[uuid.UUID]uuid.UUID),
		healthCh:        lb.health,
	}
	lb.controller.mu.Lock()
	require.NoError(t, lb.controller.recomputeAndApply())
	lb.controller.mu.Unlock()

	lb.controller.startAssignmentLoop(ctx)
	go lb.controller.healthLoop(ctx)
	return lb
}

func (lb *loadBalancer) setHealth(backend int, state types.State) {
	lb.t.Helper()
	target := lb.controller.backends[backend]
	lb.health <- types.BackendStatusEntry{BackendId: target.Id, State: state}
	require.Eventually(lb.t, func() bool {
		lb.controller.mu.Lock()
		defer lb.controller.mu.Unlock()
		return target.Status.State == state
	}, 5*time.Second, time.Millisecond)
}

func (lb *loadBalancer) sendPacket(session uuid.UUID) uuid.UUID {
	lb.t.Helper()
	backend, isNewSession := lb.routeLikeTheKernel(session)
	if !isNewSession {
		return backend
	}
	require.Eventually(lb.t, func() bool {
		lb.assignments.Chan <- bpfadapter.Assignment{SessionId: session, BackendId: backend}
		time.Sleep(time.Millisecond)
		lb.controller.mu.Lock()
		defer lb.controller.mu.Unlock()
		_, known := lb.controller.sessionMap[session]
		return known
	}, 5*time.Second, time.Millisecond)
	return backend
}

func (lb *loadBalancer) routeLikeTheKernel(session uuid.UUID) (uuid.UUID, bool) {
	lb.controller.mu.Lock()
	defer lb.controller.mu.Unlock()

	index, isKnown := lb.sessions.GetActiveMap()[session]
	if !isKnown {
		var hash uint32
		for _, octet := range session {
			hash = uint32(int32(int8(octet))) + (hash << 6) + (hash << 16) - hash
		}
		index = lb.lookupTable.GetActiveArray()[hash%lb.controller.lookupTableSize]
		lb.sessions.GetActiveMap()[session] = index
	}
	return lb.backends.GetActiveArray()[index].Id, !isKnown
}

func numberedSession(number int) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, fmt.Appendf(nil, "session-%d", number))
}

func (lb *loadBalancer) startSessions(first, count int) map[uuid.UUID]uuid.UUID {
	lb.t.Helper()
	placement := make(map[uuid.UUID]uuid.UUID, count)
	for number := first; number < first+count; number++ {
		session := numberedSession(number)
		placement[session] = lb.sendPacket(session)
	}
	return placement
}

func TestASessionOnAHealthyBackendStaysThereWhenAnotherBackendGoesDownAndComesBack(t *testing.T) {
	for failing := range 3 {
		t.Run(fmt.Sprintf("backend %d fails", failing), func(t *testing.T) {
			lb := startLoadBalancer(t, 3)
			placement := lb.startSessions(0, 30)
			failingID := lb.controller.backends[failing].Id

			for _, state := range []types.State{
				types.StateUnavailable, types.StateAvailable,
				types.StateUnavailable, types.StateAvailable,
			} {
				lb.setHealth(failing, state)
				for session, backend := range placement {
					if backend != failingID {
						require.Equal(t, backend, lb.sendPacket(session))
					}
				}
			}
		})
	}
}

func TestASessionThatStartsDuringAnOutageStaysThereWhenTheBackendsComeBack(t *testing.T) {
	lb := startLoadBalancer(t, 4)
	lb.setHealth(0, types.StateUnavailable)
	lb.setHealth(1, types.StateUnavailable)
	placement := lb.startSessions(0, 30)

	for _, backend := range []int{1, 0} {
		lb.setHealth(backend, types.StateAvailable)
		for session, expected := range placement {
			require.Equal(t, expected, lb.sendPacket(session))
		}
	}
}

func TestASessionLeavesABackendThatGoesDown(t *testing.T) {
	lb := startLoadBalancer(t, 3)
	placement := lb.startSessions(0, 30)
	failingID := lb.controller.backends[1].Id

	lb.setHealth(1, types.StateUnavailable)
	for session, backend := range placement {
		newBackend, isNewForTheKernel := lb.routeLikeTheKernel(session)
		require.Equal(t, backend == failingID, isNewForTheKernel)
		require.NotEqual(t, failingID, newBackend)
	}
}
