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
package util_test

import (
	"slices"
	"testing"

	"github.com/alexandremahdhaoui/udplb/internal/util"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

var (
	exampleSession = uuid.MustParse("01020304-0506-0708-090a-0b0c0d0e0f10")
	exampleHeader  = []byte{0x55, 0x55, 0x49, 0x44, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
)

func TestTheSessionHeaderHoldsTheDocumentedBytesInTheDocumentedOrder(t *testing.T) {
	assert.Equal(t, exampleHeader, util.SessionHeader(exampleSession))
	assert.Equal(t, util.SessionHeaderLength, len(exampleHeader))
}

func TestTheSessionOfAFrameOfUDPRustIsReadable(t *testing.T) {
	session, isSession := util.SessionOfDatagram(slices.Concat(exampleHeader, []byte{1, 133, 0x0a, 0x02, 0x68, 0x69}))
	assert.True(t, isSession)
	assert.Equal(t, exampleSession, session)
}

func TestTheSessionOfADatagramThatHoldsOnlyTheHeaderIsReadable(t *testing.T) {
	session, isSession := util.SessionOfDatagram(exampleHeader)
	assert.True(t, isSession)
	assert.Equal(t, exampleSession, session)
}

func TestADatagramWithoutTheWholeHeaderHasNoSession(t *testing.T) {
	for _, datagram := range [][]byte{
		nil,
		exampleHeader[:util.SessionHeaderLength-1],
		slices.Concat([]byte("DIUU"), exampleSession[:]),
		slices.Concat([]byte("UUIE"), exampleSession[:]),
	} {
		_, isSession := util.SessionOfDatagram(datagram)
		assert.False(t, isSession, "%x", datagram)
	}
}
