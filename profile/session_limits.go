package profile

// A short JSON array of zeros can otherwise allocate millions of window
// structs before cleanState gets to apply the session limits. Count array
// slots (including nested arrays) before decoding. The writer needs at
// most 6,000 open tabs, 250 closed tabs, 26 sets of 64 groups and under
// 48,000 history entries (at least 32 bytes charged per entry).
func sessionShapeOK(b []byte) bool {
	var slots [12]int
	depth, total := 0, 0
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '"':
			for i++; i < len(b); i++ {
				if b[i] == '\\' {
					i++
				} else if b[i] == '"' {
					break
				}
			}
		case '[', '{':
			if depth == len(slots) {
				return false
			}
			slots[depth] = 0
			if b[i] == '[' {
				slots[depth] = 1
				total++
			}
			depth++
		case ']', '}':
			if depth == 0 {
				return false
			}
			depth--
		case ',':
			if depth > 0 && slots[depth-1] > 0 {
				slots[depth-1]++
				total++
				if slots[depth-1] > MaxSessionTabs {
					return false
				}
			}
		}
		if total > 65536 {
			return false
		}
	}
	return depth == 0
}
