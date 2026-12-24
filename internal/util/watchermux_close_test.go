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
package util

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAWatchCanEndWhileADispatchRuns(t *testing.T) {
	for name, dispatch := range map[string]WatcherMuxDispatchFunc[int]{
		"without waiting": NonBlockingDispatchFunc[int],
		"with a timeout":  NewDispatchFuncWithTimeout[int](10 * time.Second),
	} {
		t.Run(name, func(t *testing.T) {
			for range 2000 {
				mux := NewWatcherMux(1, dispatch)
				_, cancel := mux.Watch(NoFilter)
				_, cancelOther := mux.Watch(NoFilter)

				var senders sync.WaitGroup
				for range 4 {
					senders.Add(1)
					go func() {
						defer senders.Done()
						mux.Dispatch(1)
					}()
				}
				cancel()
				cancelOther()
				senders.Wait()
			}
		})
	}
}

func TestTheMuxCanCloseWhileADispatchWaitsForAWatcher(t *testing.T) {
	mux := NewWatcherMux(1, NewDispatchFuncWithTimeout[int](time.Minute))
	ch, cancel := mux.Watch(NoFilter)
	mux.Dispatch(1)

	dispatched := make(chan struct{})
	go func() {
		defer close(dispatched)
		mux.Dispatch(2)
	}()
	time.Sleep(20 * time.Millisecond)

	require.NoError(t, mux.Close())
	select {
	case <-dispatched:
	case <-time.After(10 * time.Second):
		t.Fatal("the dispatch still waits after the mux closed")
	}
	require.Equal(t, 1, recvWithTimeout(t, ch, time.Second))
	_, isOpen := <-ch
	require.False(t, isOpen)
	require.NotPanics(t, cancel)
	require.NotPanics(t, cancel)
}
