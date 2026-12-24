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
	"bytes"
	"slices"

	"github.com/google/uuid"
)

const (
	sessionHeaderPrefix = "UUID"
	SessionHeaderLength = len(sessionHeaderPrefix) + len(uuid.UUID{})
)

func SessionHeader(session uuid.UUID) []byte {
	return slices.Concat([]byte(sessionHeaderPrefix), session[:])
}

func SessionOfDatagram(datagram []byte) (uuid.UUID, bool) {
	if len(datagram) < SessionHeaderLength || !bytes.HasPrefix(datagram, []byte(sessionHeaderPrefix)) {
		return uuid.Nil, false
	}
	return uuid.UUID(datagram[len(sessionHeaderPrefix):SessionHeaderLength]), true
}
