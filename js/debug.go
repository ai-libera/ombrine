package js

import (
	"crypto/sha256"
	"encoding/binary"
)

const (
	debugMaxName = 2048
	debugMaxText = 512 << 10
)

// DebugSourceID identifies a complete classic script by its execution name
// and original text. Scripts outside the inspector's limits have no ID (zero).
func DebugSourceID(name, text string) [32]byte {
	return debugSourceID(name, text, false)
}

// DebugModuleSourceID identifies a complete module. A classic script with
// the same name and text has a separate identity.
func DebugModuleSourceID(name, text string) [32]byte {
	return debugSourceID(name, text, true)
}

func debugSourceID(name, text string, module bool) [32]byte {
	if len(name) > debugMaxName || len(text) > debugMaxText {
		return [32]byte{}
	}
	length := uint32(len(name))
	if module {
		length |= 1 << 31 // the name limit leaves this bit free for the goal
	}
	h := sha256.New()
	h.Write(binary.LittleEndian.AppendUint32(nil, length))
	h.Write([]byte(name))
	h.Write([]byte(text))
	var id [32]byte
	h.Sum(id[:0])
	return id
}

func (fc *FuncCode) debugSourceID() [32]byte {
	return debugSourceID(fc.source.Name, fc.source.Text, fc.module != nil)
}
