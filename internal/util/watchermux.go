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
package util

import (
	"sync"
	"time"
)

var WatcherMuxRecommendedBufferSize = 10

func NewWatcherMux[T any](
	channelBufferSize int,
	dispatchFunc WatcherMuxDispatchFunc[T],
) *WatcherMux[T] {
	return &WatcherMux[T]{
		watchers:          make(map[int]*watcher[T]),
		watcherChCapacity: channelBufferSize,
		mu:                &sync.Mutex{},
		dispatchFunc:      dispatchFunc,
		doneCh:            make(chan struct{}),
	}
}

type FilterFunc func(v any) bool

var NoFilter FilterFunc = nil

type watcher[T any] struct {
	ch        chan T
	doneCh    chan struct{}
	filter    FilterFunc
	closeOnce sync.Once
	sending   sync.RWMutex
}

func (w *watcher[T]) close() {
	w.closeOnce.Do(func() {
		close(w.doneCh)
		w.sending.Lock()
		defer w.sending.Unlock()
		close(w.ch)
	})
}

func (w *watcher[T]) whileOpen(send func()) {
	w.sending.RLock()
	defer w.sending.RUnlock()
	select {
	case <-w.doneCh:
	default:
		send()
	}
}

type WatcherMux[T any] struct {
	watchers          map[int]*watcher[T]
	watcherIdCount    int
	watcherChCapacity int

	dispatchFunc WatcherMuxDispatchFunc[T]

	mu     *sync.Mutex
	doneCh chan struct{}
}

func (wm *WatcherMux[T]) Watch(filter FilterFunc) (<-chan T, func()) {
	w := &watcher[T]{
		ch:     make(chan T, wm.watcherChCapacity),
		doneCh: make(chan struct{}),
		filter: filter,
	}

	wm.mu.Lock()
	defer wm.mu.Unlock()
	id := wm.watcherIdCount
	wm.watcherIdCount += 1
	wm.watchers[id] = w

	return w.ch, func() {
		wm.mu.Lock()
		defer wm.mu.Unlock()
		w.close()
		delete(wm.watchers, id)
	}
}

func (wm *WatcherMux[T]) Dispatch(v T) {
	wm.dispatchFunc(wm, v)
}

func (wm *WatcherMux[T]) getWatcherList() []*watcher[T] {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	out := make([]*watcher[T], len(wm.watchers))
	i := 0
	for w := range wm.watchers {
		out[i] = wm.watchers[w]
		i++
	}
	return out
}

func (wm *WatcherMux[T]) Done() <-chan struct{} {
	return wm.doneCh
}

func (wm *WatcherMux[T]) Close() error {
	for _, w := range wm.getWatcherList() {
		w.close()
	}
	close(wm.doneCh)
	return nil
}

type (
	WatcherMuxDispatchFunc[T any] func(*WatcherMux[T], T)
)

func NonBlockingDispatchFunc[T any](wm *WatcherMux[T], v T) {
	for _, w := range wm.getWatcherList() {
		if w.filter != nil && !w.filter(v) {
			continue
		}
		w.whileOpen(func() {
			select {
			case w.ch <- v:
			default:
			}
		})
	}
}

func NewDispatchFuncWithTimeout[T any](timeoutDuration time.Duration) WatcherMuxDispatchFunc[T] {
	return func(w *WatcherMux[T], v T) {
		for _, w := range w.getWatcherList() {
			dispatchOne(w, timeoutDuration, v)
		}
	}
}

func NewDispatchFuncWithTimeoutAndWorkerPool[T any](
	workerPoolQueue chan<- func(),
	timeoutDuration time.Duration,
) WatcherMuxDispatchFunc[T] {
	return func(w *WatcherMux[T], v T) {
		for _, w := range w.getWatcherList() {
			workerPoolQueue <- func() {
				dispatchOne(w, timeoutDuration, v)
			}
		}
	}
}

func dispatchOne[T any](w *watcher[T], timeoutDuration time.Duration, v T) {
	if w.filter != nil && !w.filter(v) {
		return
	}

	w.whileOpen(func() {
		select {
		case <-w.doneCh:
		case w.ch <- v:
		case <-time.After(timeoutDuration):
		}
	})
}
