package js

import (
	"sort"
	"strconv"
	"strings"

	"browser/js/syntax"
)

// DebugBytecode describes one page of the bytecode actually compiled in
// this runtime. Function indexes and pages start at zero. Source locations
// are one-based, with UTF-16 columns. No field refers to a live JS value.
type DebugBytecode struct {
	Found, Truncated      bool
	Function, Page, Pages int
	MatchPC               int // nearest instruction on the requested source line, -1 if none
	Functions             []DebugFunction
	Rows                  []DebugInstruction
}

// DebugFunction describes a script body or nested function. Words counts
// the complete, original code array, including operands. Lazy means this
// runtime hasn't compiled the body yet. Viewing it never forces compilation.
type DebugFunction struct {
	Index, Line, Column, Params, Locals, Words int
	Name                                       string
	Lazy, Truncated                            bool
}

// DebugInstruction is a physical instruction in the bytecode array. PC is
// the word offset used by the VM, including for jumps into a fused sequence.
type DebugInstruction struct {
	PC, Line, Column   int
	Opcode, Operands   string
	Name               string // optional static property, global or identifier label
	Target, TargetPage int    // single direct destination, or -1 when unavailable
}

// DebugBytecodeLimit caps the numeric bytecode and position arrays retained
// by the inspector in one runtime, measured in bytes.
const DebugBytecodeLimit = 512 << 10

// DebugBytecodeBytes reports the current usage of DebugBytecodeLimit.
func (rt *Runtime) DebugBytecodeBytes() int {
	if rt.bytecode == nil {
		return 0
	}
	return rt.bytecode.bytes
}

const (
	debugBytecodeNames     = 1024
	debugBytecodeScripts   = 128
	debugBytecodeFunctions = 512
	debugBytecodePerScript = 128
	debugBytecodeWords     = 16 << 10
	debugBytecodeRows      = 80
)

// Keep only immutable numeric arrays, short labels and source identities.
// The archive holds no FuncCode pointers or runtime state. The runtime
// memory walker accounts for the archive's slices and maps normally.
type bytecodeArchive struct {
	expected            map[[32]byte]bool
	scripts             map[[32]byte]*bytecodeScript
	sourceNames         map[string]bool
	bytes, count, names int
	revision            uint64
}
type bytecodeScript struct {
	id        [32]byte
	textHash  uint64
	functions []bytecodeFunction
	truncated bool
}
type bytecodeFunction struct {
	info       DebugFunction
	start, end int
	kind       syntax.FuncKind
	code       []int32
	lines      []pcPos
	names      []string
}

// DebugBytecodeRevision changes as scripts and lazily compiled functions
// become available. A live inspector can reuse its last immutable page
// without rebuilding a source position index on every refresh.
func (rt *Runtime) DebugBytecodeRevision() uint64 {
	if rt.bytecode == nil {
		return 0
	}
	return rt.bytecode.revision
}

// ExpectDebugBytecode opts in a particular complete classic script, before
// it executes. Only scripts explicitly selected by their embedder are saved.
// Like DebugBytecode, call on the runtime's goroutine.
func (rt *Runtime) ExpectDebugBytecode(name, text string) {
	rt.expectDebugBytecode(name, DebugSourceID(name, text))
}

// ExpectDebugModuleBytecode opts in a particular complete module, before it
// compiles. Call on the runtime's goroutine.
func (rt *Runtime) ExpectDebugModuleBytecode(name, text string) {
	rt.expectDebugBytecode(name, DebugModuleSourceID(name, text))
}

func (rt *Runtime) expectDebugBytecode(name string, id [32]byte) {
	if id == [32]byte{} {
		return
	}
	if rt.bytecode == nil {
		rt.bytecode = &bytecodeArchive{
			expected:    make(map[[32]byte]bool),
			scripts:     make(map[[32]byte]*bytecodeScript),
			sourceNames: make(map[string]bool),
		}
	}
	a := rt.bytecode
	if len(a.expected)+len(a.scripts) < debugBytecodeScripts && a.scripts[id] == nil {
		a.expected[id] = true
		if !a.sourceNames[name] {
			a.sourceNames[strings.Clone(name)] = true
		}
	}
}

func (a *bytecodeArchive) capture(fc *FuncCode) {
	if fc.source == nil || fc.isEval || fc.unit == nil || fc.unit.debugCode != nil || !a.sourceNames[fc.source.Name] {
		return
	}
	id := fc.debugSourceID()
	s := a.scripts[id]
	if s == nil {
		if !a.expected[id] {
			return
		}
		delete(a.expected, id)
		s = &bytecodeScript{id: id, textHash: hashSource(fc.source.Text)}
		a.scripts[id] = s
		a.save(s, fc, -1)
	}
	// Each execution has its own function headers. Link the compilation
	// unit so a lazy body can fill the listing from any of those instances.
	fc.unit.debugCode = s
}

// A lazy stub can be fulfilled by fresh compilation or by adopting shared
// code. Only update the originating script when this runtime actually
// compiles or adopts the function.
func (a *bytecodeArchive) compiled(s *bytecodeScript, fc *FuncCode) {
	if fc.lazy != nil {
		return
	}
	for i := range s.functions {
		f := &s.functions[i]
		if f.info.Lazy && f.start == fc.srcStart && f.end == fc.srcEnd && f.kind == fc.kind {
			a.save(s, fc, i)
			return
		}
	}
}

// Breadth first, limiting the queue as well as the result. A lazy body
// replaces its own entry and appends children so indexes stay stable.
func (a *bytecodeArchive) save(s *bytecodeScript, root *FuncCode, replace int) {
	a.revision++
	room := min(debugBytecodeFunctions-a.count, debugBytecodePerScript-len(s.functions))
	if room <= 0 && replace < 0 {
		s.truncated = true
		return
	}
	queue := []*FuncCode{root}
	for len(queue) > 0 {
		fc := queue[0]
		queue = queue[1:]
		index := replace
		if index < 0 {
			index = len(s.functions)
			s.functions = append(s.functions, bytecodeFunction{})
			a.count++
			room--
		}
		replace = -1
		fn := &s.functions[index]
		name := fc.name[:min(128, len(fc.name))]
		fn.info = DebugFunction{
			Index: index, Name: strings.Clone(strings.ToValidUTF8(name, "�")),
			Params: fc.nparams, Locals: fc.nlocals, Words: len(fc.code), Lazy: fc.lazy != nil,
		}
		fn.start, fn.end, fn.kind = fc.srcStart, fc.srcEnd, fc.kind
		if fc.lazy != nil {
			continue
		}
		// At most one position entry per word. Clip both arrays, rather
		// than retaining a tiny view of a potentially very large function.
		n := min(len(fc.code), debugBytecodeWords, (DebugBytecodeLimit-a.bytes)/12)
		lineCount := min(len(fc.lines), n)
		fn.code = append(make([]int32, 0, n), fc.code[:n]...)
		fn.lines = append(make([]pcPos, 0, lineCount), fc.lines[:lineCount]...)
		a.bytes += 4*n + 8*lineCount
		// Only short, static keys. Never retain PropertyKey, the source
		// backing string, a symbol, an object or an entry from the value pool.
		keys := min(64, len(fc.names), debugBytecodeNames-a.names)
		if keys > 0 && n > 0 {
			fn.names = make([]string, keys)
			for i, key := range fc.names[:keys] {
				if !key.IsSymbol() && len(key.name) <= 96 {
					fn.names[i] = strings.Clone(key.String())
				}
			}
			a.names += keys
		}
		fn.info.Truncated = n < len(fc.code)
		take := min(len(fc.funcs), room-len(queue))
		if take < len(fc.funcs) || fn.info.Truncated {
			s.truncated = true
		}
		queue = append(queue, fc.funcs[:take]...)
	}
}

// DebugBytecode reads a captured script using its original text for
// source positions. It does not evaluate code or walk globals. Oversized
// selections clamp to the last available function or page.
func (rt *Runtime) DebugBytecode(id [32]byte, text string, function, page int) DebugBytecode {
	return rt.debugBytecode(id, text, function, page, -1)
}

// DebugBytecodeAt selects the innermost known function enclosing a byte
// offset in the original script. On an executable line it opens the page
// containing the nearest instruction. Lazy functions stay lazy.
func (rt *Runtime) DebugBytecodeAt(id [32]byte, text string, offset int) DebugBytecode {
	return rt.debugBytecode(id, text, 0, 0, offset)
}

func (rt *Runtime) debugBytecode(id [32]byte, text string, function, page, offset int) DebugBytecode {
	if rt.bytecode == nil || len(text) > debugMaxText {
		return DebugBytecode{}
	}
	s := rt.bytecode.scripts[id]
	if s == nil || len(s.functions) == 0 || s.textHash != hashSource(text) {
		return DebugBytecode{}
	}
	out := DebugBytecode{Found: true, Truncated: s.truncated, MatchPC: -1, Function: max(0, min(function, len(s.functions)-1))}
	src := syntax.NewSource("", text)
	span := len(text)
	for i, f := range s.functions {
		if offset >= 0 && offset >= f.start && offset < f.end && f.end-f.start <= span {
			out.Function, span = i, f.end-f.start
		}
		info := f.info
		info.Line, info.Column = src.Position(f.start)
		out.Functions = append(out.Functions, info)
	}
	f := s.functions[out.Function]
	if len(f.code) == 0 {
		return out
	}
	// opInfo gives the original width of a fused sequence's first
	// instruction. Its suffix instructions remain jump targets in the
	// VM, so retain every physical PC and also decode all fused operands.
	fc := &FuncCode{source: src, code: f.code, funcBody: &funcBody{lines: f.lines}}
	line, distance := 0, len(text)+1
	if offset >= 0 && offset < len(text) && len(f.lines) > 0 {
		line, _ = src.Position(offset)
	}
	// Keep only page starts. Even the longest captured code needs at
	// most 205 offsets, independent of the requested page number.
	var starts []int
	for pc, i := 0, 0; pc < len(f.code); i++ {
		width := bytecodeWidth(f.code, pc)
		if width == 0 {
			break
		}
		if i%debugBytecodeRows == 0 {
			starts = append(starts, pc)
		}
		if line > 0 && distance > 0 {
			at := fc.sourceOffsetAt(pc)
			delta := max(at-offset, offset-at)
			if delta < distance {
				if l, _ := src.Position(at); l == line {
					out.MatchPC, distance, page = pc, delta, len(starts)-1
				}
			}
		}
		pc += width
	}
	out.Pages = len(starts)
	if out.Pages == 0 {
		return out
	}
	out.Page = max(0, min(page, out.Pages-1))
	for pc := starts[out.Page]; pc < len(f.code) && len(out.Rows) < debugBytecodeRows; {
		width := bytecodeWidth(f.code, pc)
		if width == 0 {
			break
		}
		ln, col := fc.position(pc)
		row := DebugInstruction{
			PC: pc, Line: ln, Column: col,
			Opcode: opInfo[f.code[pc]].name, Operands: bytecodeOperands(f.code, pc),
		}
		row.Name = f.nameAt(pc)
		row.Target, row.TargetPage = f.destination(pc, starts)
		out.Rows = append(out.Rows, row)
		pc += width
	}
	return out
}

func bytecodeWidth(code []int32, pc int) int {
	if pc < 0 || pc >= len(code) || code[pc] < 0 || code[pc] >= numOps {
		return 0
	}
	width := 1 + opInfo[code[pc]].n
	if width > len(code)-pc {
		return 0
	}
	return width
}

func bytecodeOperands(code []int32, pc int) string {
	// The peephole pass leaves each subsequent instruction in place. A
	// suffix may itself have been fused, but only its original width counts.
	parts := 1
	switch op := code[pc]; {
	case op >= opFThisGetProp && op <= opFEnvChkBitXor:
		parts = 2
	case op == opFLocalGetElem || op == opFIncLocal || op == opFDecLocal:
		parts = 3
	case op == opFLocalLtLocalJumpF || op == opFLocalLeLocalJumpF || op == opFLocalIntLtJumpF:
		parts = 4
	}
	var b strings.Builder
	for range parts {
		w := bytecodeWidth(code, pc)
		if w == 0 {
			b.WriteString(" …")
			break
		}
		for i, v := range code[pc+1 : pc+w] {
			if i > 0 {
				b.WriteByte(' ')
			} else if b.Len() > 0 {
				b.WriteString(" + ")
			}
			b.WriteString(strconv.Itoa(int(v)))
		}
		pc += w
	}
	return b.String()
}

// nameAt decodes a static name operand only for instructions whose
// operand is a property or identifier index, including fused accesses.
func (f *bytecodeFunction) nameAt(pc int) string {
	var offset int
	switch f.code[pc] {
	case opGetGlobal, opPutGlobal, opGetGlobalTypeof, opInitGlobalLex,
		opGetName, opPutName, opGetNameThis, opTypeofName, opDeleteName,
		opResolveName, opGetRef, opPutRef, opGetProp, opPutProp, opGetMethod,
		opDeleteProp, opDefineFieldName, opFPutPropPop:
		offset = 1
	case opFThisGetProp, opGetImport:
		offset = 2
	case opFArgGetProp, opFLocalGetProp:
		offset = 3
	default:
		return ""
	}
	if pc+offset < len(f.code) {
		if i := int(f.code[pc+offset]); i >= 0 && i < len(f.names) {
			return f.names[i]
		}
	}
	return ""
}

// destination follows the same word offsets as the interpreter. Switch
// table indexes and dynamic branches do not identify a single target.
func (f *bytecodeFunction) destination(pc int, starts []int) (int, int) {
	var offset int
	switch f.code[pc] {
	case opJump, opJumpIfFalse, opJumpIfTrue, opJumpIfFalseKeep, opJumpIfTrueKeep,
		opJumpIfNotNullishKeep, opJumpIfNullish, opJumpIfNullishCall, opJumpIfNotUndef,
		opTryEnter, opIterResult, opResumeGen:
		offset = 1
	case opCaseJump, opIterStep, opForInNext, opDelegateCheck, opAsyncIterClose, opAsyncIterCloseQuiet,
		opFLtJumpF, opFGtJumpF, opFLeJumpF, opFGeJumpF, opFSeqJumpF, opFSneJumpF, opFSeqJumpT, opFSneJumpT:
		offset = 2
	case opJumpIfEqInt:
		offset = 3
	case opFEnvJumpTK:
		offset = 4
	case opFLocalLtLocalJumpF, opFLocalLeLocalJumpF, opFLocalIntLtJumpF:
		offset = 6
	default:
		return -1, -1
	}
	if pc+offset >= len(f.code) {
		return -1, -1
	}
	target := int(f.code[pc+offset])
	if target < 0 || target >= len(f.code) {
		return -1, -1
	}
	page := sort.SearchInts(starts, target+1) - 1
	if page >= 0 {
		// Avoid links to operand words or an instruction clipped at the cap.
		for at := starts[page]; at <= target; {
			width := bytecodeWidth(f.code, at)
			if width == 0 {
				break
			}
			if at == target {
				return target, page
			}
			at += width
		}
	}
	return -1, -1
}
