package js

import "strings"

// Register and argument slots normally have no names at runtime. Keep a
// bounded map in the immutable bytecode so an inspector attached after
// compilation can still show them. Captured variables already have names
// on their runtime environment descriptors.
type debugBinding struct {
	name       string
	slot       int32 // register number or ^argumentIndex
	start, end int32 // pc range; zero end means function scope
	declEnd    int32 // lexical initialization in source order, or -1 for an environment slot
}

func (c *compiler) debugBindings(s *scope) {
	s.debugStart = len(c.fc.debugNames)
	for b := range s.bindingsInSlotOrder {
		if len(c.fc.debugNames) >= 64 {
			break
		}
		if b.loc != locReg && b.loc != locArg && b.loc != locEnv || b.name == "" || len(b.name) > 128 || b.kind == bHidden || b.kind == bPrivate {
			continue
		}
		x := debugBinding{name: b.name, slot: int32(b.index), start: int32(len(c.code))}
		switch b.loc {
		case locArg:
			x.slot = ^x.slot
		case locEnv:
			// A captured block binding can shadow a register in an enclosing
			// scope. Keep its place in declaration order even though its actual
			// value is in the environment.
			x.declEnd = -1
		}
		if b.isLexical() && b.noTDZInit() {
			x.declEnd = b.declEnd
		}
		c.fc.debugNames = append(c.fc.debugNames, x)
	}
}

func (vm *vm) debugLocals(f *frame, pc int, capture *debugPreviewCapture) (out []DebugLocal, previews []DebugPreview) {
	seen := map[string]bool{}
	vm.debugBindings(f, pc, func(name string, v Value) bool {
		if name == "" || len(name) > 128 || seen[name] {
			return true
		}
		seen[name] = true
		out = append(out, DebugLocal{Name: strings.Clone(name), Value: vm.debugValue(v)})
		previews = capture.appendObject(previews, name, v)
		return len(out) < 32
	})
	return out, previews
}

// Inspect slots directly, innermost scope first. Never evaluate an
// expression, ask a proxy for properties, force a lazy value or invoke an
// accessor. A false result stops the walk at the first matching binding.
func (vm *vm) debugBindings(f *frame, pc int, yield func(string, Value) bool) {
	at := f.code.sourceOffsetAt(pc)
	names := f.code.debugNames
	for i := len(names) - 1; i >= 0; i-- {
		x := names[i]
		if pc < int(x.start) || x.end != 0 && pc >= int(x.end) {
			continue
		}
		if x.declEnd < 0 {
			for env, n := f.env, 0; env != nil && n < 8; env, n = env.parent, n+1 {
				if env.desc != nil && int(x.slot) < len(env.desc.names) && int(x.slot) < len(env.slots) && env.desc.names[x.slot] == x.name {
					if !yield(x.name, env.slots[x.slot]) {
						return
					}
					break
				}
			}
			continue
		}
		slot := f.lb + x.slot
		if x.slot < 0 {
			slot = f.base + (^x.slot)
		}
		v := vm.stack[slot]
		if int(x.declEnd) > at {
			v = empty
		}
		if !yield(x.name, v) {
			return
		}
	}
	for env, n := f.env, 0; env != nil && n < 8; env, n = env.parent, n+1 {
		if env.desc == nil {
			continue
		}
		for i, name := range env.desc.names[:min(64, len(env.desc.names), len(env.slots))] {
			if !yield(name, env.slots[i]) {
				return
			}
		}
		// Imports live in linked cells. Read them at module scope so a
		// nearer register or environment binding still takes precedence.
		if m := f.code.module; m != nil && env == m.env {
			for i, entry := range m.info.Imports[:min(64, len(m.info.Imports), len(m.imports))] {
				if !yield(entry.LocalName, m.imports[i].get()) {
					return
				}
			}
		}
	}
	if f.code.isTopLevel {
		for _, g := range f.code.globals {
			for _, list := range [][]string{g.lets, g.consts, g.vars, g.funcs} {
				for _, name := range list[:min(len(list), 64)] {
					if len(name) > 128 {
						continue
					}
					if b := vm.rt.globalLex[name]; b != nil {
						if !yield(name, b.v) {
							return
						}
						continue
					}
					o := vm.rt.global
					if i := o.shape.lookup(wkey(name)); i >= 0 && o.shape.props[i].flags&pAccessor == 0 {
						if !yield(name, o.slots[i]) {
							return
						}
					}
				}
			}
		}
	}
}
