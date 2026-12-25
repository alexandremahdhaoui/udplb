/*
 * Copyright 2025 Alexandre Mahdhaoui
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
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"sync"
	"time"

	bpfadapter "github.com/alexandremahdhaoui/udplb/internal/adapter/bpf"
	monitoradapter "github.com/alexandremahdhaoui/udplb/internal/adapter/monitor"
	rltadapter "github.com/alexandremahdhaoui/udplb/internal/adapter/rlt"
	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/alexandremahdhaoui/udplb/internal/util"
	"github.com/google/uuid"
)

var (
	ErrCreatingController = errors.New("creating controller")
	ErrInvalidConfig      = errors.New("invalid config")
)

const (
	defaultProbeInterval = 5 * time.Second
	defaultProbeTimeout  = 2 * time.Second

	shortestRetryWait = 5 * time.Millisecond
	longestRetryWait  = time.Second
)

type Controller struct {
	config   types.Config
	backends []*types.Backend

	lookupTableSize uint32

	bpfProg types.Runnable
	bpfMgr  bpfadapter.DataStructureManager

	mu                sync.Mutex
	sessionMap        map[uuid.UUID]uuid.UUID
	lookupTable       []uint32
	kernelIndexByID   map[uuid.UUID]uint32
	misplacedSessions chan struct{}
	healthMux         *util.WatcherMux[types.BackendStatusEntry]
	healthMonitor     types.Runnable
	healthCh          <-chan types.BackendStatusEntry
	healthCancel      func()
}

func New(config types.Config) (*Controller, error) {
	iface, err := net.InterfaceByName(config.Ifname)
	if err != nil {
		return nil, fmt.Errorf("%w: interface %q: %w", ErrCreatingController, config.Ifname, err)
	}

	ip := net.ParseIP(config.IP)
	if ip == nil {
		return nil, fmt.Errorf("%w: %w: cannot parse IP %q", ErrCreatingController, ErrInvalidConfig, config.IP)
	}

	backends, err := buildBackends(config)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCreatingController, err)
	}

	lookupTableSize := computeLookupTableSize(len(backends))

	backendSpecs := make(map[uuid.UUID]types.BackendSpec)
	for _, b := range backends {
		backendSpecs[b.Id] = b.Spec
	}

	healthMux := util.NewWatcherMux[types.BackendStatusEntry](
		100,
		util.NewDispatchFuncWithTimeout[types.BackendStatusEntry](time.Second),
	)
	healthMonitor := monitoradapter.NewBackendState(
		backendSpecs,
		defaultProbeInterval,
		defaultProbeTimeout,
		healthMux,
	)
	healthCh, healthCancel := healthMonitor.Watch()

	assignmentMux := util.NewWatcherMux[types.Assignment](
		100,
		util.NewDispatchFuncWithTimeout[types.Assignment](time.Second),
	)

	bpfProg, bpfMgr, err := bpfadapter.New(
		uuid.New(),
		iface,
		ip,
		config.Port,
		lookupTableSize,
		assignmentMux,
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCreatingController, err)
	}

	return &Controller{
		config:            config,
		backends:          backends,
		lookupTableSize:   lookupTableSize,
		bpfProg:           bpfProg,
		bpfMgr:            bpfMgr,
		sessionMap:        make(map[uuid.UUID]uuid.UUID),
		misplacedSessions: make(chan struct{}, 1),
		healthMux:         healthMux,
		healthMonitor:     healthMonitor,
		healthCh:          healthCh,
		healthCancel:      healthCancel,
	}, nil
}

func (c *Controller) Run(ctx context.Context) error {
	if err := c.bpfProg.Run(ctx); err != nil {
		return err
	}
	c.startAssignmentLoop(ctx)
	if err := c.bpfMgr.Run(ctx); err != nil {
		return err
	}

	if err := c.healthMonitor.Run(ctx); err != nil {
		return err
	}
	go c.healthLoop(ctx)

	c.mu.Lock()
	if err := c.recomputeAndApply(); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	return nil
}

func (c *Controller) Close() error {
	var errs error
	c.healthCancel()
	if err := c.healthMonitor.Close(); err != nil {
		errs = errors.Join(errs, err)
	}
	if err := c.bpfMgr.Close(); err != nil {
		errs = errors.Join(errs, err)
	}
	if err := c.bpfProg.Close(); err != nil {
		errs = errors.Join(errs, err)
	}
	return errs
}

func (c *Controller) startAssignmentLoop(ctx context.Context) {
	ch, cancel := c.bpfMgr.WatchAssignment()
	go func() {
		defer cancel()
		c.assignmentLoop(ctx, ch)
	}()
}

func (c *Controller) assignmentLoop(ctx context.Context, ch <-chan types.Assignment) {
	for {
		select {
		case <-ctx.Done():
			return
		case assignment, ok := <-ch:
			if !ok {
				return
			}
			if c.rememberSession(assignment) {
				select {
				case c.misplacedSessions <- struct{}{}:
				default:
				}
			}
		}
	}
}

func (c *Controller) rememberSession(assignment types.Assignment) (isMisplaced bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	kernelIndex, isInTheKernel := c.kernelIndexByID[c.sessionMap[assignment.SessionId]]
	if !isInTheKernel {
		c.sessionMap[assignment.SessionId] = assignment.BackendId
		kernelIndex, isInTheKernel = c.kernelIndexByID[assignment.BackendId]
	}
	return isInTheKernel &&
		c.lookupTable[kernelHash(assignment.SessionId)%c.lookupTableSize] != kernelIndex
}

func kernelHash(session uuid.UUID) (hash uint32) {
	for _, octet := range session {
		hash = uint32(int32(int8(octet))) + (hash << 6) + (hash << 16) - hash
	}
	return hash
}

func (c *Controller) healthLoop(ctx context.Context) {
	var retry <-chan time.Time
	wait := shortestRetryWait

	for {
		var entry types.BackendStatusEntry
		needsWrite := false
		select {
		case <-ctx.Done():
			return
		case <-retry:
			needsWrite = true
		case <-c.misplacedSessions:
			needsWrite = retry == nil
		case received, ok := <-c.healthCh:
			if !ok {
				return
			}
			entry = received
		}

		c.mu.Lock()
		needsWrite = c.setState(entry) || needsWrite
		var err error
		if needsWrite {
			err = c.recomputeAndApply()
		}
		c.mu.Unlock()

		if !needsWrite {
			continue
		}
		if err == nil {
			retry, wait = nil, shortestRetryWait
			continue
		}
		slog.ErrorContext(ctx, "failed to write the backends to the kernel",
			"err", err.Error(), "retry_in", wait)
		retry = time.After(wait)
		wait = min(2*wait, longestRetryWait)
	}
}

func (c *Controller) setState(entry types.BackendStatusEntry) (isChanged bool) {
	for _, b := range c.backends {
		if b.Id == entry.BackendId && b.Status.State != entry.State {
			b.Status.State = entry.State
			return true
		}
	}
	return false
}

func (c *Controller) recomputeAndApply() error {
	available := filterAvailable(c.backends)
	if len(available) == 0 {
		slog.Warn("no available backends -- skipping SetObjects")
		return nil
	}

	lookupTable := rltadapter.ReverseCoordinatesLookupTable(available, c.lookupTableSize)

	kernelIndexByID := make(map[uuid.UUID]uint32, len(available))
	for i, b := range available {
		kernelIndexByID[b.Id] = uint32(i)
	}

	kernelSessionMap := make(map[uuid.UUID]uint32, len(c.sessionMap))
	for sessionID, backendID := range c.sessionMap {
		kernelIndex, isAvailable := kernelIndexByID[backendID]
		if isAvailable {
			kernelSessionMap[sessionID] = kernelIndex
		}
	}

	backendValues := make([]types.Backend, len(available))
	for i, b := range available {
		backendValues[i] = *b
	}

	if err := c.bpfMgr.SetObjects(backendValues, lookupTable, kernelSessionMap); err != nil {
		return err
	}
	c.lookupTable, c.kernelIndexByID = lookupTable, kernelIndexByID

	maps.DeleteFunc(c.sessionMap, func(sessionID, _ uuid.UUID) bool {
		_, isInTheKernel := kernelSessionMap[sessionID]
		return !isInTheKernel
	})
	return nil
}

func buildBackends(config types.Config) ([]*types.Backend, error) {
	var out []*types.Backend
	for i, bc := range config.Backends {
		if !bc.Enabled {
			continue
		}

		ip := net.ParseIP(bc.IP)
		if ip == nil {
			return nil, fmt.Errorf("%w: backend[%d]: cannot parse IP %q", ErrInvalidConfig, i, bc.IP)
		}

		mac, err := net.ParseMAC(bc.MAC)
		if err != nil {
			return nil, fmt.Errorf("%w: backend[%d]: %w", ErrInvalidConfig, i, err)
		}

		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(fmt.Sprintf("%s:%d", bc.IP, bc.Port)))

		b := types.NewBackend(id, types.BackendSpec{
			IP:      ip,
			Port:    bc.Port,
			MacAddr: mac,
			State:   types.StateAvailable,
		}, types.BackendStatus{
			State: types.StateAvailable,
		})

		out = append(out, b)
	}
	return out, nil
}

var lookupTablePrimes = []uint32{7, 13, 23, 47, 97, 197, 397, 797}

func computeLookupTableSize(n int) uint32 {
	target := uint32(2 * n)
	for _, p := range lookupTablePrimes {
		if p >= target {
			return p
		}
	}
	return lookupTablePrimes[len(lookupTablePrimes)-1]
}

func filterAvailable(backends []*types.Backend) []*types.Backend {
	var out []*types.Backend
	for _, b := range backends {
		if b.Spec.State == types.StateAvailable && b.Status.State == types.StateAvailable {
			out = append(out, b)
		}
	}
	return out
}
