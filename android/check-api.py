#!/usr/bin/env python3
"""Verify that android/shell bytecode and source guard every API > minSdk.

Compiles android/shell/src against android.jar (or inspects an existing
--classes directory), parses the compiled JVM .class files directly, and runs
a forward dataflow analysis over Build.VERSION.SDK_INT branches to compute the
guaranteed minimum Android API level at every instruction and inner class.
Every class, interface, method, field, and inlined compile-time constant
introduced after AndroidManifest.xml's minSdkVersion must be guarded by a
dominating Build.VERSION.SDK_INT check.
"""

import argparse
import os
import re
import struct
import subprocess
import sys
import xml.etree.ElementTree as ET
from collections import deque
from pathlib import Path


def parse_api(s):
    if not s:
        return (1, 0)
    parts = s.strip().split(".")
    major = int(parts[0])
    minor = int(parts[1]) if len(parts) > 1 else 0
    return (major, minor)


def fmt_api(ver):
    return f"{ver[0]}.{ver[1]}" if ver[1] else str(ver[0])


def read_min_sdk(manifest_path):
    tree = ET.parse(manifest_path)
    ns = "{http://schemas.android.com/apk/res/android}"
    el = tree.find("uses-sdk")
    if el is None:
        raise RuntimeError(f"no <uses-sdk> in {manifest_path}")
    val = el.get(ns + "minSdkVersion")
    if not val:
        raise RuntimeError(f"no android:minSdkVersion in {manifest_path}")
    return int(val)


def find_platform(sdk_root, platform):
    platforms_dir = Path(sdk_root) / "platforms"
    if platform:
        p = platforms_dir / platform
        if (p / "android.jar").is_file() and (p / "data" / "api-versions.xml").is_file():
            return p
        raise RuntimeError(f"SDK platform {p} missing android.jar or data/api-versions.xml")
    candidates = []
    if platforms_dir.is_dir():
        for p in sorted(platforms_dir.iterdir()):
            if (p / "android.jar").is_file() and (p / "data" / "api-versions.xml").is_file():
                m = re.match(r"android-(\d+(?:\.\d+)?)", p.name)
                key = parse_api(m.group(1)) if m else (0, 0)
                candidates.append((key, p))
    if not candidates:
        raise RuntimeError(f"no usable platform with api-versions.xml under {platforms_dir}")
    candidates.sort()
    return candidates[-1][1]


class ApiDatabase:
    def __init__(self, xml_path, min_sdk):
        self.min_sdk = (min_sdk, 0)
        self.classes = {}  # internal_name -> dict
        self.simple_fields = {}  # simple_or_qualified_owner -> {field: (owner, since)}
        self._load(xml_path)

    def _load(self, xml_path):
        root = ET.parse(xml_path).getroot()
        for cls in root.findall("class"):
            name = cls.get("name")
            removed = cls.get("removed")
            if removed and parse_api(removed) <= self.min_sdk:
                continue
            since = parse_api(cls.get("since", "1"))
            extends = []
            implements = []
            methods = {}
            fields = {}
            for ch in cls:
                ch_rem = ch.get("removed")
                if ch_rem and parse_api(ch_rem) <= self.min_sdk:
                    continue
                if ch.tag == "extends":
                    extends.append((ch.get("name"), parse_api(ch.get("since", "1"))))
                elif ch.tag == "implements":
                    implements.append((ch.get("name"), parse_api(ch.get("since", "1"))))
                elif ch.tag == "method":
                    m_since = max(since, parse_api(ch.get("since")) if ch.get("since") else since)
                    methods[ch.get("name")] = m_since
                elif ch.tag == "field":
                    f_since = max(since, parse_api(ch.get("since")) if ch.get("since") else since)
                    fname = ch.get("name")
                    fields[fname] = f_since
            self.classes[name] = {
                "since": since,
                "extends": extends,
                "implements": implements,
                "methods": methods,
                "fields": fields,
            }
            if fields:
                # Index short Java names (e.g., "SurfaceView", "CodecCapabilities",
                # "Manifest.permission") for inlined compile-time constant scanning.
                dot_name = name.replace("/", ".").replace("$", ".")
                parts = dot_name.split(".")
                keys = set()
                keys.add(parts[-1])
                if len(parts) >= 2:
                    keys.add(".".join(parts[-2:]))
                if len(parts) >= 3:
                    keys.add(".".join(parts[-3:]))
                keys.add(dot_name)
                for k in keys:
                    bucket = self.simple_fields.setdefault(k, {})
                    for fname, f_since in fields.items():
                        if f_since > self.min_sdk:
                            bucket.setdefault(fname, []).append((name, f_since))

    def class_since(self, name):
        if name.startswith("["):
            elem = name.lstrip("[")
            if elem.startswith("L") and elem.endswith(";"):
                return self.class_since(elem[1:-1])
            return (1, 0)
        info = self.classes.get(name)
        return info["since"] if info else (1, 0)

    def member_since(self, owner, kind, member_key, app_supers):
        """Return the minimum Android API level where owner.member_key exists."""
        if owner.startswith("["):
            owner = "java/lang/Object"
        owner_floor = self.class_since(owner)
        # BFS over inheritance graph (app classes + api-versions.xml).
        # Take the minimum required API across all paths that supply the exact
        # member signature, because a subclass overriding an API-1 method does
        # not prevent virtual dispatch on API 29.
        best = None
        visited = {}
        queue = deque([(owner, owner_floor)])
        while queue:
            cls, floor = queue.popleft()
            prev = visited.get(cls)
            if prev is not None and prev <= floor:
                continue
            visited[cls] = floor
            if cls in app_supers:
                for sup in app_supers[cls]:
                    if sup:
                        queue.append((sup, floor))
                continue
            info = self.classes.get(cls)
            if info is None:
                continue
            table = info["methods"] if kind == "method" else info["fields"]
            if member_key in table:
                cand = max(floor, table[member_key])
                if best is None or cand < best:
                    best = cand
            for sup, edge_since in info["extends"]:
                queue.append((sup, max(floor, edge_since)))
            for iface, edge_since in info["implements"]:
                queue.append((iface, max(floor, edge_since)))
        return best if best is not None else owner_floor


# ---- Minimal JVM .class parser ----------------------------------------------

class ClassFile:
    def __init__(self, path):
        data = Path(path).read_bytes()
        self.path = str(path)
        self.pos = 0
        self.data = data
        magic, _minor, _major = self._unpack(">IHH")
        if magic != 0xCAFEBABE:
            raise ValueError(f"not a class file: {path}")
        cp_count = self._u2()
        self.cp = [None] * cp_count
        i = 1
        while i < cp_count:
            tag = self._u1()
            if tag == 1:  # Utf8
                n = self._u2()
                raw = self.data[self.pos:self.pos + n]
                self.pos += n
                self.cp[i] = ("Utf8", raw.decode("utf-8", errors="replace"))
            elif tag == 3:  # Integer
                self.cp[i] = ("Integer", self._unpack(">i")[0])
            elif tag == 4:  # Float
                self.cp[i] = ("Float", self._unpack(">f")[0])
            elif tag == 5:  # Long
                self.cp[i] = ("Long", self._unpack(">q")[0])
                i += 1
            elif tag == 6:  # Double
                self.cp[i] = ("Double", self._unpack(">d")[0])
                i += 1
            elif tag in (7, 8, 16, 19, 20):  # Class, String, MethodType, Module, Package
                names = {7: "Class", 8: "String", 16: "MethodType", 19: "Module", 20: "Package"}
                self.cp[i] = (names[tag], self._u2())
            elif tag in (9, 10, 11, 12, 17, 18):
                names = {
                    9: "Fieldref", 10: "Methodref", 11: "InterfaceMethodref",
                    12: "NameAndType", 17: "Dynamic", 18: "InvokeDynamic",
                }
                self.cp[i] = (names[tag], self._u2(), self._u2())
            elif tag == 15:  # MethodHandle
                self.cp[i] = ("MethodHandle", self._u1(), self._u2())
            else:
                raise ValueError(f"unknown constant pool tag {tag} in {path}")
            i += 1

        self.access_flags = self._u2()
        self.name = self._cp_class(self._u2())
        sup_idx = self._u2()
        self.super_name = self._cp_class(sup_idx) if sup_idx else None
        iface_count = self._u2()
        self.interfaces = [self._cp_class(self._u2()) for _ in range(iface_count)]

        fields_count = self._u2()
        self.fields = []
        for _ in range(fields_count):
            af = self._u2()
            fname = self._cp_utf8(self._u2())
            fdesc = self._cp_utf8(self._u2())
            self._skip_attrs()
            self.fields.append((af, fname, fdesc))

        methods_count = self._u2()
        self.methods = []
        for _ in range(methods_count):
            af = self._u2()
            mname = self._cp_utf8(self._u2())
            mdesc = self._cp_utf8(self._u2())
            code = None
            exceptions = []
            lines = {}
            attr_count = self._u2()
            for _ in range(attr_count):
                aname = self._cp_utf8(self._u2())
                alen = self._u4()
                end = self.pos + alen
                if aname == "Code":
                    _max_stack = self._u2()
                    _max_locals = self._u2()
                    code_len = self._u4()
                    code = self.data[self.pos:self.pos + code_len]
                    self.pos += code_len
                    ex_len = self._u2()
                    for _ in range(ex_len):
                        start_pc, end_pc, handler_pc, catch_type = self._unpack(">HHHH")
                        catch_cls = self._cp_class(catch_type) if catch_type else None
                        exceptions.append((start_pc, end_pc, handler_pc, catch_cls))
                    sub_count = self._u2()
                    for _ in range(sub_count):
                        sname = self._cp_utf8(self._u2())
                        slen = self._u4()
                        send = self.pos + slen
                        if sname == "LineNumberTable":
                            lcnt = self._u2()
                            for _ in range(lcnt):
                                start_pc, line_no = self._unpack(">HH")
                                lines[start_pc] = line_no
                        self.pos = send
                self.pos = end
            self.methods.append({
                "access": af,
                "name": mname,
                "desc": mdesc,
                "code": code,
                "exceptions": exceptions,
                "lines": lines,
            })

        self.source_file = self.name.split("/")[-1].split("$")[0] + ".java"
        attr_count = self._u2()
        for _ in range(attr_count):
            aname = self._cp_utf8(self._u2())
            alen = self._u4()
            end = self.pos + alen
            if aname == "SourceFile":
                self.source_file = self._cp_utf8(self._u2())
            self.pos = end

    def _unpack(self, fmt):
        sz = struct.calcsize(fmt)
        vals = struct.unpack_from(fmt, self.data, self.pos)
        self.pos += sz
        return vals

    def _u1(self):
        v = self.data[self.pos]
        self.pos += 1
        return v

    def _u2(self):
        return self._unpack(">H")[0]

    def _u4(self):
        return self._unpack(">I")[0]

    def _skip_attrs(self):
        n = self._u2()
        for _ in range(n):
            self.pos += 2
            alen = self._u4()
            self.pos += alen

    def _cp_utf8(self, idx):
        return self.cp[idx][1]

    def _cp_class(self, idx):
        return self._cp_utf8(self.cp[idx][1])

    def cp_member(self, idx):
        tag, cls_idx, nat_idx = self.cp[idx]
        owner = self._cp_class(cls_idx)
        _, name_idx, desc_idx = self.cp[nat_idx]
        return tag, owner, self._cp_utf8(name_idx), self._cp_utf8(desc_idx)


# ---- Bytecode decoding ------------------------------------------------------

# Fixed-length opcodes (operand byte count excluding opcode itself).
FIXED_OP_LEN = {}
for _op in (
    list(range(0x00, 0x10)) + list(range(0x1A, 0x36)) + list(range(0x3B, 0x84))
    + list(range(0x85, 0x99)) + [0xAC, 0xAD, 0xAE, 0xAF, 0xB0, 0xB1, 0xBE, 0xBF, 0xC2, 0xC3]
):
    FIXED_OP_LEN[_op] = 0
for _op in [0x10, 0x12, 0x15, 0x16, 0x17, 0x18, 0x19, 0x36, 0x37, 0x38, 0x39, 0x3A, 0xA9, 0xBC]:
    FIXED_OP_LEN[_op] = 1
for _op in (
    [0x11, 0x13, 0x14, 0x84] + list(range(0x99, 0xA9))
    + [0xB2, 0xB3, 0xB4, 0xB5, 0xB6, 0xB7, 0xB8, 0xBB, 0xBD, 0xC0, 0xC1, 0xC6, 0xC7]
):
    FIXED_OP_LEN[_op] = 2
FIXED_OP_LEN[0xC5] = 3  # multianewarray
for _op in [0xB9, 0xBA, 0xC8, 0xC9]:  # invokeinterface, invokedynamic, goto_w, jsr_w
    FIXED_OP_LEN[_op] = 4


def decode_bytecode(code):
    """Return list of (pc, op, operand_bytes, next_pc)."""
    insns = []
    pc = 0
    n = len(code)
    while pc < n:
        op = code[pc]
        if op in FIXED_OP_LEN:
            oplen = FIXED_OP_LEN[op]
            insns.append((pc, op, code[pc + 1:pc + 1 + oplen], pc + 1 + oplen))
            pc += 1 + oplen
        elif op == 0xAA:  # tableswitch
            pad = (4 - ((pc + 1) % 4)) % 4
            p = pc + 1 + pad
            default, low, high = struct.unpack_from(">iii", code, p)
            p += 12 + 4 * (high - low + 1)
            insns.append((pc, op, code[pc + 1:p], p))
            pc = p
        elif op == 0xAB:  # lookupswitch
            pad = (4 - ((pc + 1) % 4)) % 4
            p = pc + 1 + pad
            default, npairs = struct.unpack_from(">ii", code, p)
            p += 8 + 8 * npairs
            insns.append((pc, op, code[pc + 1:p], p))
            pc = p
        elif op == 0xC4:  # wide
            sub = code[pc + 1]
            oplen = 5 if sub == 0x84 else 3
            insns.append((pc, op, code[pc + 1:pc + 1 + oplen], pc + 1 + oplen))
            pc += 1 + oplen
        else:
            raise ValueError(f"unsupported opcode 0x{op:02x} at pc {pc}")
    return insns


def desc_arg_slots_and_ret(desc):
    """Return (arg_count_in_words, ret_words) for stack simulation."""
    i = 1
    args = 0
    while desc[i] != ")":
        c = desc[i]
        if c in ("J", "D"):
            args += 2
            i += 1
        elif c == "L":
            args += 1
            i = desc.index(";", i) + 1
        elif c == "[":
            args += 1
            while desc[i] == "[":
                i += 1
            if desc[i] == "L":
                i = desc.index(";", i) + 1
            else:
                i += 1
        else:
            args += 1
            i += 1
    ret = desc[i + 1]
    ret_words = 0 if ret == "V" else (2 if ret in ("J", "D") else 1)
    return args, ret_words


# ---- Dataflow analysis for Build.VERSION.SDK_INT guards ---------------------

SDK_INT = ("SDK_INT",)
UNK = ("UNK",)


def const_val(v):
    return ("CONST", v)


def join_val(a, b):
    return a if a == b else UNK


def join_state(old, incoming):
    """Meet of two abstract states (min_sdk, stack_tuple, locals_tuple)."""
    if old is None:
        return incoming
    min_sdk = min(old[0], incoming[0])
    # Stack depths match on valid bytecode; be defensive if anything diverges.
    if len(old[1]) == len(incoming[1]):
        stk = tuple(join_val(x, y) for x, y in zip(old[1], incoming[1]))
    else:
        stk = ()
    locs = {}
    for k in set(old[2].keys()) & set(incoming[2].keys()):
        v = join_val(old[2][k], incoming[2][k])
        if v != UNK:
            locs[k] = v
    return (min_sdk, stk, locs)


def sdk_guard_edges(op, a, b, cur_sdk):
    """Given if_icmp* comparing (a, b), return (branch_sdk, fallthrough_sdk)."""
    # Normalize to SDK_INT <rel> K.
    # opcodes: 0x9F eq, 0xA0 ne, 0xA1 lt, 0xA2 ge, 0xA3 gt, 0xA4 le
    if a == SDK_INT and b[0] == "CONST":
        k = b[1]
        if op == 0x9F:    # branch: SDK == k; fall: SDK != k
            return max(cur_sdk, k), cur_sdk
        if op == 0xA0:    # branch: SDK != k; fall: SDK == k
            return cur_sdk, max(cur_sdk, k)
        if op == 0xA1:    # branch: SDK < k;  fall: SDK >= k
            return cur_sdk, max(cur_sdk, k)
        if op == 0xA2:    # branch: SDK >= k; fall: SDK < k
            return max(cur_sdk, k), cur_sdk
        if op == 0xA3:    # branch: SDK > k;  fall: SDK <= k
            return max(cur_sdk, k + 1), cur_sdk
        if op == 0xA4:    # branch: SDK <= k; fall: SDK > k
            return cur_sdk, max(cur_sdk, k + 1)
    elif b == SDK_INT and a[0] == "CONST":
        k = a[1]
        if op == 0x9F:    # k == SDK
            return max(cur_sdk, k), cur_sdk
        if op == 0xA0:    # k != SDK
            return cur_sdk, max(cur_sdk, k)
        if op == 0xA1:    # k < SDK  => SDK >= k + 1
            return max(cur_sdk, k + 1), cur_sdk
        if op == 0xA2:    # k >= SDK => fall: SDK > k => SDK >= k + 1
            return cur_sdk, max(cur_sdk, k + 1)
        if op == 0xA3:    # k > SDK  => fall: SDK >= k
            return cur_sdk, max(cur_sdk, k)
        if op == 0xA4:    # k <= SDK => SDK >= k
            return max(cur_sdk, k), cur_sdk
    return cur_sdk, cur_sdk


def analyze_method(cf, method, entry_sdk):
    """Compute {pc: guaranteed_min_sdk} for every reachable instruction."""
    code = method["code"]
    if not code:
        return {}
    insns = decode_bytecode(code)
    by_pc = {pc: (op, arg, nxt) for pc, op, arg, nxt in insns}

    states = {}
    init = (entry_sdk, (), {})
    states[0] = init
    work = deque([0])

    # Pre-index exception handlers covering each pc.
    ex_table = method["exceptions"]

    def push_edge(target_pc, st):
        if target_pc not in by_pc:
            return
        old = states.get(target_pc)
        merged = join_state(old, st)
        if merged != old:
            states[target_pc] = merged
            work.append(target_pc)

    def popn(stk, n):
        return stk[:-n] if n and len(stk) >= n else (() if n else stk)

    def push(stk, *vals):
        return stk + vals

    while work:
        pc = work.popleft()
        cur_sdk, stk, locs = states[pc]
        op, arg, nxt = by_pc[pc]

        # Propagate cur_sdk into any enclosing exception handler.
        for start_pc, end_pc, handler_pc, _catch_cls in ex_table:
            if start_pc <= pc < end_pc:
                push_edge(handler_pc, (cur_sdk, (UNK,), dict(locs)))

        # Unconditional / multi-way control flow.
        if op in (0xAC, 0xAD, 0xAE, 0xAF, 0xB0, 0xB1, 0xBF, 0xA9):
            continue
        if op == 0xA7:  # goto
            off = struct.unpack(">h", arg)[0]
            push_edge(pc + off, (cur_sdk, stk, dict(locs)))
            continue
        if op == 0xC8:  # goto_w
            off = struct.unpack(">i", arg)[0]
            push_edge(pc + off, (cur_sdk, stk, dict(locs)))
            continue
        if op in (0xA8, 0xC9):  # jsr / jsr_w
            off = struct.unpack(">h" if op == 0xA8 else ">i", arg)[0]
            push_edge(pc + off, (cur_sdk, push(stk, UNK), dict(locs)))
            continue
        if op == 0xAA:  # tableswitch
            pad = (4 - ((pc + 1) % 4)) % 4
            default, low, high = struct.unpack_from(">iii", arg, pad)
            stk2 = popn(stk, 1)
            push_edge(pc + default, (cur_sdk, stk2, dict(locs)))
            for j in range(high - low + 1):
                off = struct.unpack_from(">i", arg, pad + 12 + 4 * j)[0]
                push_edge(pc + off, (cur_sdk, stk2, dict(locs)))
            continue
        if op == 0xAB:  # lookupswitch
            pad = (4 - ((pc + 1) % 4)) % 4
            default, npairs = struct.unpack_from(">ii", arg, pad)
            stk2 = popn(stk, 1)
            push_edge(pc + default, (cur_sdk, stk2, dict(locs)))
            for j in range(npairs):
                off = struct.unpack_from(">i", arg, pad + 8 + 8 * j + 4)[0]
                push_edge(pc + off, (cur_sdk, stk2, dict(locs)))
            continue

        # Conditional branches.
        if 0x9F <= op <= 0xA4:  # if_icmp*
            off = struct.unpack(">h", arg)[0]
            a = stk[-2] if len(stk) >= 2 else UNK
            b = stk[-1] if len(stk) >= 1 else UNK
            stk2 = popn(stk, 2)
            br_sdk, fall_sdk = sdk_guard_edges(op, a, b, cur_sdk)
            push_edge(pc + off, (br_sdk, stk2, dict(locs)))
            push_edge(nxt, (fall_sdk, stk2, dict(locs)))
            continue
        if (0x99 <= op <= 0x9E) or op in (0xC6, 0xC7):  # if*, ifnull, ifnonnull
            off = struct.unpack(">h", arg)[0]
            stk2 = popn(stk, 1)
            push_edge(pc + off, (cur_sdk, stk2, dict(locs)))
            push_edge(nxt, (cur_sdk, stk2, dict(locs)))
            continue
        if op in (0xA5, 0xA6):  # if_acmpeq, if_acmpne
            off = struct.unpack(">h", arg)[0]
            stk2 = popn(stk, 2)
            push_edge(pc + off, (cur_sdk, stk2, dict(locs)))
            push_edge(nxt, (cur_sdk, stk2, dict(locs)))
            continue

        # Straight-line stack + local simulation.
        stk2 = stk
        locs2 = dict(locs)
        if op == 0x00:  # nop
            pass
        elif op == 0x01:  # aconst_null
            stk2 = push(stk, UNK)
        elif 0x02 <= op <= 0x08:  # iconst_m1..iconst_5
            stk2 = push(stk, const_val(op - 0x03))
        elif op in (0x09, 0x0A, 0x0E, 0x0F):  # lconst, dconst
            stk2 = push(stk, UNK, UNK)
        elif op in (0x0B, 0x0C, 0x0D):  # fconst
            stk2 = push(stk, UNK)
        elif op == 0x10:  # bipush
            stk2 = push(stk, const_val(struct.unpack(">b", arg)[0]))
        elif op == 0x11:  # sipush
            stk2 = push(stk, const_val(struct.unpack(">h", arg)[0]))
        elif op in (0x12, 0x13):  # ldc, ldc_w
            idx = arg[0] if op == 0x12 else struct.unpack(">H", arg)[0]
            entry = cf.cp[idx]
            if entry and entry[0] == "Integer":
                stk2 = push(stk, const_val(entry[1]))
            else:
                stk2 = push(stk, UNK)
        elif op == 0x14:  # ldc2_w
            stk2 = push(stk, UNK, UNK)
        elif op == 0x15:  # iload
            stk2 = push(stk, locs.get(arg[0], UNK))
        elif 0x1A <= op <= 0x1D:  # iload_0..3
            stk2 = push(stk, locs.get(op - 0x1A, UNK))
        elif op in (0x16, 0x18) or (0x1E <= op <= 0x21) or (0x26 <= op <= 0x29):  # lload, dload
            stk2 = push(stk, UNK, UNK)
        elif op in (0x17, 0x19) or (0x22 <= op <= 0x25) or (0x2A <= op <= 0x2D):  # fload, aload
            stk2 = push(stk, UNK)
        elif op in (0x2E, 0x30, 0x32, 0x33, 0x34, 0x35):  # *aload (1-word)
            stk2 = push(popn(stk, 2), UNK)
        elif op in (0x2F, 0x31):  # laload, daload
            stk2 = push(popn(stk, 2), UNK, UNK)
        elif op == 0x36:  # istore
            val = stk[-1] if stk else UNK
            stk2 = popn(stk, 1)
            if val == UNK:
                locs2.pop(arg[0], None)
            else:
                locs2[arg[0]] = val
        elif 0x3B <= op <= 0x3E:  # istore_0..3
            idx = op - 0x3B
            val = stk[-1] if stk else UNK
            stk2 = popn(stk, 1)
            if val == UNK:
                locs2.pop(idx, None)
            else:
                locs2[idx] = val
        elif op in (0x37, 0x39):  # lstore, dstore
            stk2 = popn(stk, 2)
            locs2.pop(arg[0], None)
            locs2.pop(arg[0] + 1, None)
        elif (0x3F <= op <= 0x42) or (0x47 <= op <= 0x4A):  # lstore_*, dstore_*
            idx = (op - 0x3F) if op <= 0x42 else (op - 0x47)
            stk2 = popn(stk, 2)
            locs2.pop(idx, None)
            locs2.pop(idx + 1, None)
        elif op in (0x38, 0x3A):  # fstore, astore
            stk2 = popn(stk, 1)
            locs2.pop(arg[0], None)
        elif (0x43 <= op <= 0x46) or (0x4B <= op <= 0x4E):  # fstore_*, astore_*
            idx = (op - 0x43) if op <= 0x46 else (op - 0x4B)
            stk2 = popn(stk, 1)
            locs2.pop(idx, None)
        elif op in (0x4F, 0x51, 0x53, 0x54, 0x55, 0x56):  # *astore (1-word)
            stk2 = popn(stk, 3)
        elif op in (0x50, 0x52):  # lastore, dastore
            stk2 = popn(stk, 4)
        elif op == 0x57:  # pop
            stk2 = popn(stk, 1)
        elif op == 0x58:  # pop2
            stk2 = popn(stk, 2)
        elif op == 0x59:  # dup
            stk2 = push(stk, stk[-1] if stk else UNK)
        elif op == 0x5A:  # dup_x1
            if len(stk) >= 2:
                stk2 = stk[:-2] + (stk[-1], stk[-2], stk[-1])
            else:
                stk2 = push(stk, UNK)
        elif op == 0x5B:  # dup_x2
            if len(stk) >= 3:
                stk2 = stk[:-3] + (stk[-1], stk[-3], stk[-2], stk[-1])
            else:
                stk2 = push(stk, UNK)
        elif op == 0x5C:  # dup2
            if len(stk) >= 2:
                stk2 = stk + stk[-2:]
            else:
                stk2 = push(stk, UNK, UNK)
        elif op == 0x5D:  # dup2_x1
            if len(stk) >= 3:
                stk2 = stk[:-3] + stk[-2:] + (stk[-3],) + stk[-2:]
            else:
                stk2 = push(stk, UNK, UNK)
        elif op == 0x5E:  # dup2_x2
            if len(stk) >= 4:
                stk2 = stk[:-4] + stk[-2:] + stk[-4:-2] + stk[-2:]
            else:
                stk2 = push(stk, UNK, UNK)
        elif op == 0x5F:  # swap
            if len(stk) >= 2:
                stk2 = stk[:-2] + (stk[-1], stk[-2])
        elif op == 0x84:  # iinc
            locs2.pop(arg[0], None)
        elif op == 0xC4:  # wide
            sub = arg[0]
            lidx = struct.unpack_from(">H", arg, 1)[0]
            if sub == 0x15:
                stk2 = push(stk, locs.get(lidx, UNK))
            elif sub in (0x16, 0x18):
                stk2 = push(stk, UNK, UNK)
            elif sub in (0x17, 0x19):
                stk2 = push(stk, UNK)
            elif sub == 0x36:
                val = stk[-1] if stk else UNK
                stk2 = popn(stk, 1)
                if val == UNK:
                    locs2.pop(lidx, None)
                else:
                    locs2[lidx] = val
            elif sub in (0x37, 0x39):
                stk2 = popn(stk, 2)
                locs2.pop(lidx, None)
                locs2.pop(lidx + 1, None)
            elif sub in (0x38, 0x3A):
                stk2 = popn(stk, 1)
                locs2.pop(lidx, None)
            elif sub == 0x84:
                locs2.pop(lidx, None)
        elif op == 0xB2:  # getstatic
            idx = struct.unpack(">H", arg)[0]
            _, owner, fname, fdesc = cf.cp_member(idx)
            if owner == "android/os/Build$VERSION" and fname == "SDK_INT" and fdesc == "I":
                stk2 = push(stk, SDK_INT)
            elif fdesc in ("J", "D"):
                stk2 = push(stk, UNK, UNK)
            else:
                stk2 = push(stk, UNK)
        elif op == 0xB3:  # putstatic
            idx = struct.unpack(">H", arg)[0]
            _, _o, _f, fdesc = cf.cp_member(idx)
            stk2 = popn(stk, 2 if fdesc in ("J", "D") else 1)
        elif op == 0xB4:  # getfield
            idx = struct.unpack(">H", arg)[0]
            _, _o, _f, fdesc = cf.cp_member(idx)
            stk2 = push(popn(stk, 1), UNK, UNK) if fdesc in ("J", "D") else push(popn(stk, 1), UNK)
        elif op == 0xB5:  # putfield
            idx = struct.unpack(">H", arg)[0]
            _, _o, _f, fdesc = cf.cp_member(idx)
            stk2 = popn(stk, 3 if fdesc in ("J", "D") else 2)
        elif op in (0xB6, 0xB7, 0xB8, 0xB9):  # invoke*
            idx = struct.unpack_from(">H", arg, 0)[0]
            _, _o, _m, mdesc = cf.cp_member(idx)
            nargs, nret = desc_arg_slots_and_ret(mdesc)
            pop_words = nargs + (0 if op == 0xB8 else 1)
            stk2 = popn(stk, pop_words)
            if nret == 1:
                stk2 = push(stk2, UNK)
            elif nret == 2:
                stk2 = push(stk2, UNK, UNK)
        elif op == 0xBA:  # invokedynamic
            idx = struct.unpack_from(">H", arg, 0)[0]
            _, _bsm, nat_idx = cf.cp[idx]
            _, _nidx, didx = cf.cp[nat_idx]
            mdesc = cf._cp_utf8(didx)
            nargs, nret = desc_arg_slots_and_ret(mdesc)
            stk2 = popn(stk, nargs)
            if nret == 1:
                stk2 = push(stk2, UNK)
            elif nret == 2:
                stk2 = push(stk2, UNK, UNK)
        elif op == 0xBB:  # new
            stk2 = push(stk, UNK)
        elif op in (0xBC, 0xBD, 0xBE, 0xC0, 0xC1):  # newarray, anewarray, arraylength, checkcast, instanceof
            stk2 = push(popn(stk, 1), UNK)
        elif op == 0xC5:  # multianewarray
            dims = arg[2]
            stk2 = push(popn(stk, dims), UNK)
        elif op in (0xC2, 0xC3):  # monitorenter, monitorexit
            stk2 = popn(stk, 1)
        # Arithmetic / conversion opcodes (0x60..0x98).
        elif op in (0x60, 0x62, 0x64, 0x66, 0x68, 0x6A, 0x6C, 0x6E, 0x70, 0x72,
                    0x78, 0x7A, 0x7C, 0x7E, 0x80, 0x82, 0x95, 0x96):
            stk2 = push(popn(stk, 2), UNK)
        elif op in (0x61, 0x63, 0x65, 0x67, 0x69, 0x6B, 0x6D, 0x6F, 0x71, 0x73, 0x7F, 0x81, 0x83):
            stk2 = push(popn(stk, 4), UNK, UNK)
        elif op in (0x79, 0x7B, 0x7D):  # lshl, lshr, lushr (long + int -> long)
            stk2 = push(popn(stk, 3), UNK, UNK)
        elif op in (0x74, 0x76, 0x86, 0x8B, 0x91, 0x92, 0x93):  # 1->1
            stk2 = push(popn(stk, 1), UNK)
        elif op in (0x75, 0x77, 0x8A, 0x8F):  # 2->2
            stk2 = push(popn(stk, 2), UNK, UNK)
        elif op in (0x85, 0x87, 0x8C, 0x8D):  # 1->2
            stk2 = push(popn(stk, 1), UNK, UNK)
        elif op in (0x88, 0x89, 0x8E, 0x90):  # 2->1
            stk2 = push(popn(stk, 2), UNK)
        elif op in (0x94, 0x97, 0x98):  # lcmp, dcmpl, dcmpg (4->1)
            stk2 = push(popn(stk, 4), UNK)

        push_edge(nxt, (cur_sdk, stk2, locs2))

    return {pc: st[0] for pc, st in states.items()}


def line_for_pc(lines, pc):
    if not lines:
        return 0
    best = 0
    for start_pc, line_no in sorted(lines.items()):
        if start_pc <= pc:
            best = line_no
        else:
            break
    return best


def strip_java_comments_and_strings(text):
    """Replace comments and string/char literals with spaces while preserving newlines."""
    out = []
    i = 0
    n = len(text)
    while i < n:
        c = text[i]
        if c == "/" and i + 1 < n and text[i + 1] == "/":
            while i < n and text[i] != "\n":
                out.append(" ")
                i += 1
        elif c == "/" and i + 1 < n and text[i + 1] == "*":
            out.append("  ")
            i += 2
            while i + 1 < n and not (text[i] == "*" and text[i + 1] == "/"):
                out.append("\n" if text[i] == "\n" else " ")
                i += 1
            if i + 1 < n:
                out.append("  ")
                i += 2
        elif c in ('"', "'"):
            q = c
            out.append(" ")
            i += 1
            while i < n:
                ch = text[i]
                if ch == "\\" and i + 1 < n:
                    out.append("  ")
                    i += 2
                    continue
                out.append("\n" if ch == "\n" else " ")
                i += 1
                if ch == q:
                    break
        else:
            out.append(c)
            i += 1
    return "".join(out)


def check_classes(classes_dir, src_dir, api_db, min_sdk, verbose=False):
    class_files = []
    for p in sorted(Path(classes_dir).rglob("*.class")):
        class_files.append(ClassFile(p))
    if not class_files:
        raise RuntimeError(f"no .class files found under {classes_dir}")

    by_name = {cf.name: cf for cf in class_files}
    app_supers = {}
    for cf in class_files:
        sups = []
        if cf.super_name:
            sups.append(cf.super_name)
        sups.extend(cf.interfaces)
        app_supers[cf.name] = sups

    # Fixed-point computation of per-class entry min_sdk (anonymous/inner
    # classes only referenced inside an SDK_INT >= N branch inherit N).
    class_min = {}
    for cf in class_files:
        class_min[cf.name] = min_sdk if "$" not in cf.name else None

    # Fixed-point for private non-override helper methods as well.
    method_min = {}  # (cf.name, mname, mdesc) -> int

    for _round in range(8):
        # Compute method pc_sdk maps with current estimates.
        all_pc_sdk = {}
        ref_class_sdk = {}  # inner_class -> min sdk across all references
        call_method_sdk = {}  # (cls, mname, mdesc) -> min sdk across call sites

        for cf in class_files:
            c_sdk = class_min[cf.name] if class_min[cf.name] is not None else min_sdk
            # Class-level field/method descriptor references to inner classes
            # load them whenever the enclosing class is loaded.
            for _af, _fn, fdesc in cf.fields:
                for m in re.finditer(r"L([^;]+);", fdesc):
                    t = m.group(1)
                    if t in by_name and t != cf.name:
                        ref_class_sdk[t] = min(ref_class_sdk.get(t, c_sdk), c_sdk)
            for m in cf.methods:
                key = (cf.name, m["name"], m["desc"])
                entry = method_min.get(key, c_sdk)
                pc_sdk = analyze_method(cf, m, entry)
                all_pc_sdk[key] = pc_sdk
                if not m["code"]:
                    continue
                for pc, op, arg, _nxt in decode_bytecode(m["code"]):
                    if pc not in pc_sdk:
                        continue
                    g = pc_sdk[pc]
                    if op in (0xBB, 0xBD, 0xC0, 0xC1, 0xC5):
                        idx = struct.unpack_from(">H", arg, 0)[0]
                        target = cf._cp_class(idx).lstrip("[")
                        if target.startswith("L") and target.endswith(";"):
                            target = target[1:-1]
                        if target in by_name and target != cf.name:
                            ref_class_sdk[target] = min(ref_class_sdk.get(target, g), g)
                    elif op in (0xB2, 0xB3, 0xB4, 0xB5, 0xB6, 0xB7, 0xB8, 0xB9):
                        idx = struct.unpack_from(">H", arg, 0)[0]
                        _, owner, mname, mdesc = cf.cp_member(idx)
                        if owner in by_name and owner != cf.name:
                            ref_class_sdk[owner] = min(ref_class_sdk.get(owner, g), g)
                        if op in (0xB6, 0xB7, 0xB8) and owner in by_name:
                            ckey = (owner, mname, mdesc)
                            call_method_sdk[ckey] = min(call_method_sdk.get(ckey, g), g)
                    elif op in (0x12, 0x13):
                        idx = arg[0] if op == 0x12 else struct.unpack(">H", arg)[0]
                        ent = cf.cp[idx]
                        if ent and ent[0] == "Class":
                            target = cf._cp_utf8(ent[1])
                            if target in by_name and target != cf.name:
                                ref_class_sdk[target] = min(ref_class_sdk.get(target, g), g)

        changed = False
        for cf in class_files:
            if "$" in cf.name:
                new_c = ref_class_sdk.get(cf.name, min_sdk)
                if class_min[cf.name] != new_c:
                    class_min[cf.name] = new_c
                    changed = True
        for cf in class_files:
            c_sdk = class_min[cf.name] if class_min[cf.name] is not None else min_sdk
            for m in cf.methods:
                key = (cf.name, m["name"], m["desc"])
                is_private = (m["access"] & 0x0002) != 0
                if is_private and m["name"] not in ("<init>", "<clinit>") and key in call_method_sdk:
                    new_m = max(c_sdk, call_method_sdk[key])
                else:
                    new_m = c_sdk
                if method_min.get(key) != new_m:
                    method_min[key] = new_m
                    changed = True
        if not changed:
            break

    # Audit every class header and every reachable bytecode instruction.
    violations = []
    observed = []
    bytecode_fields = set()
    line_max_sdk = {}  # (source_file, line) -> max guaranteed sdk on that line
    line_min_sdk = {}  # (source_file, line) -> min guaranteed sdk on that line

    for cf in class_files:
        c_sdk = class_min[cf.name] if class_min[cf.name] is not None else min_sdk
        if cf.super_name:
            req = api_db.class_since(cf.super_name)
            if req > (min_sdk, 0):
                rec = (req, cf.source_file, 0, cf.name, f"extends {cf.super_name}", c_sdk)
                observed.append(rec)
                if req > (c_sdk, 0):
                    violations.append(rec)
        for iface in cf.interfaces:
            req = api_db.class_since(iface)
            if req > (min_sdk, 0):
                rec = (req, cf.source_file, 0, cf.name, f"implements {iface}", c_sdk)
                observed.append(rec)
                if req > (c_sdk, 0):
                    violations.append(rec)
        for _af, fn, fdesc in cf.fields:
            for fm in re.finditer(r"L([^;]+);", fdesc):
                req = api_db.class_since(fm.group(1))
                if req > (min_sdk, 0):
                    rec = (req, cf.source_file, 0, f"{cf.name}.{fn}", fm.group(1), c_sdk)
                    observed.append(rec)
                    if req > (c_sdk, 0):
                        violations.append(rec)

        for m in cf.methods:
            key = (cf.name, m["name"], m["desc"])
            m_sdk = method_min.get(key, c_sdk)
            for mm in re.finditer(r"L([^;]+);", m["desc"]):
                req = api_db.class_since(mm.group(1))
                if req > (min_sdk, 0):
                    rec = (req, cf.source_file, 0, f"{cf.name}.{m['name']}", mm.group(1), m_sdk)
                    observed.append(rec)
                    if req > (m_sdk, 0):
                        violations.append(rec)
            pc_sdk = all_pc_sdk.get(key, {})
            if not m["code"]:
                continue
            for pc, op, arg, _nxt in decode_bytecode(m["code"]):
                if pc not in pc_sdk:
                    continue
                g = pc_sdk[pc]
                ln = line_for_pc(m["lines"], pc)
                if ln:
                    lk = (cf.source_file, ln)
                    line_max_sdk[lk] = max(line_max_sdk.get(lk, g), g)
                    line_min_sdk[lk] = min(line_min_sdk.get(lk, g), g)

                checks = []
                if op in (0xBB, 0xBD, 0xC0, 0xC1, 0xC5):
                    idx = struct.unpack_from(">H", arg, 0)[0]
                    target = cf._cp_class(idx)
                    req = api_db.class_since(target)
                    if req > (min_sdk, 0):
                        checks.append((req, target))
                elif op in (0x12, 0x13):
                    idx = arg[0] if op == 0x12 else struct.unpack(">H", arg)[0]
                    ent = cf.cp[idx]
                    if ent and ent[0] == "Class":
                        target = cf._cp_utf8(ent[1])
                        req = api_db.class_since(target)
                        if req > (min_sdk, 0):
                            checks.append((req, target + ".class"))
                elif op in (0xB2, 0xB3, 0xB4, 0xB5):
                    idx = struct.unpack(">H", arg)[0]
                    _, owner, fname, _fdesc = cf.cp_member(idx)
                    req = api_db.member_since(owner, "field", fname, app_supers)
                    if req > (min_sdk, 0):
                        checks.append((req, f"{owner}.{fname}"))
                        bytecode_fields.add((cf.source_file, ln, f"{owner}.{fname}"))
                elif op in (0xB6, 0xB7, 0xB8, 0xB9):
                    idx = struct.unpack_from(">H", arg, 0)[0]
                    _, owner, mname, mdesc = cf.cp_member(idx)
                    req = api_db.member_since(owner, "method", mname + mdesc, app_supers)
                    if req > (min_sdk, 0):
                        checks.append((req, f"{owner}.{mname}{mdesc}"))

                for req, sym in checks:
                    rec = (req, cf.source_file, ln, f"{cf.name}.{m['name']}", sym, g)
                    observed.append(rec)
                    if req > (g, 0):
                        violations.append(rec)

    # Also scan Java sources for inlined compile-time constants (static final
    # primitive / String fields in api-versions.xml with since > min_sdk).
    if src_dir:
        const_re = re.compile(r"\b((?:[A-Za-z_]\w*\.)+)([A-Z][A-Za-z0-9_]*)\b")
        for jpath in sorted(Path(src_dir).rglob("*.java")):
            text = jpath.read_text(encoding="utf-8")
            cleaned = strip_java_comments_and_strings(text)
            imports = set()
            for im in re.finditer(r"^\s*import\s+([\w.$]+)\s*;", cleaned, re.M):
                imports.add(im.group(1))
            for lineno, line in enumerate(cleaned.splitlines(), 1):
                for m in const_re.finditer(line):
                    prefix = m.group(1).rstrip(".")
                    field = m.group(2)
                    # Try longest suffix of prefix that matches api-versions.xml.
                    cands = None
                    pparts = prefix.split(".")
                    for k in range(len(pparts)):
                        sub = ".".join(pparts[k:])
                        if sub in api_db.simple_fields and field in api_db.simple_fields[sub]:
                            cands = api_db.simple_fields[sub][field]
                            break
                    if not cands:
                        continue
                    # Narrow candidates to imported or fully-qualified Android classes.
                    matched = []
                    for owner, f_since in cands:
                        dot = owner.replace("/", ".").replace("$", ".")
                        if dot == prefix or dot.endswith("." + prefix):
                            # Check import or same package or android.* FQN
                            pkg_cls = owner.replace("/", ".").split("$")[0]
                            if prefix.startswith("android.") or pkg_cls in imports or (pkg_cls.rsplit(".", 1)[0] + ".*") in imports or any(imp.endswith("." + pparts[0]) for imp in imports):
                                matched.append((owner, f_since))
                    if not matched:
                        continue
                    req = min(s for _, s in matched)
                    owner = matched[0][0]
                    if (jpath.name, lineno, f"{owner}.{field}") in bytecode_fields:
                        continue
                    # Check guaranteed SDK on this source line. Multi-line calls
                    # can omit a LineNumberTable entry for a pure-constant argument
                    # line; if so, inherit from the statement's starting line only
                    # when no ';' or '}' separates them.
                    g = line_max_sdk.get((jpath.name, lineno))
                    if g is None:
                        lines_list = cleaned.splitlines()
                        prev_ln = lineno - 1
                        while prev_ln >= 1:
                            seg = lines_list[prev_ln - 1]
                            if (jpath.name, prev_ln) in line_max_sdk:
                                # Ensure no block/statement close occurred after prev_ln's start.
                                between = "\n".join(lines_list[prev_ln - 1:lineno - 1])
                                if "}" not in between and ";" not in between:
                                    g = line_max_sdk[(jpath.name, prev_ln)]
                                break
                            if "}" in seg or ";" in seg:
                                break
                            prev_ln -= 1
                    if g is None:
                        g = min_sdk
                    rec = (req, jpath.name, lineno, "(inlined-const)", f"{owner}.{field}", g)
                    observed.append(rec)
                    if req > (g, 0):
                        violations.append(rec)

    # Deduplicate while keeping sorted order.
    observed = sorted(set(observed), key=lambda r: (r[1], r[2], r[4], r[0]))
    violations = sorted(set(violations), key=lambda r: (r[1], r[2], r[4], r[0]))
    return observed, violations


def compile_java(src_files, android_jar, out_dir):
    out_dir = Path(out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    cmd = [
        "javac", "-nowarn", "-Xlint:-options", "-encoding", "UTF-8",
        "-source", "8", "-target", "8",
        "-bootclasspath", str(android_jar),
        "-d", str(out_dir),
    ] + [str(f) for f in sorted(src_files)]
    res = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    if res.returncode != 0:
        raise RuntimeError(f"javac failed:\n{res.stdout}{res.stderr}")


def run_self_test(android_jar, api_db, work_dir):
    """Compile synthetic guarded and unguarded Java cases and assert detection."""
    work_dir = Path(work_dir)
    cases = [
        ("unguarded_window_insets_consumed", True, """
package org.ombrine.test;
import android.view.WindowInsets;
class Case {
    WindowInsets f(WindowInsets ins) { return WindowInsets.CONSUMED; }
}
"""),
        ("guarded_window_insets_consumed_ternary", False, """
package org.ombrine.test;
import android.os.Build;
import android.view.WindowInsets;
class Case {
    @SuppressWarnings("deprecation")
    WindowInsets f(WindowInsets ins) {
        return Build.VERSION.SDK_INT >= 30 ? WindowInsets.CONSUMED : ins.consumeSystemWindowInsets();
    }
}
"""),
        ("too_low_guard_hardware_buffer_get_id", True, """
package org.ombrine.test;
import android.hardware.HardwareBuffer;
import android.os.Build;
class Case {
    long f(HardwareBuffer hb) {
        if (Build.VERSION.SDK_INT >= 31) return hb.getId();
        return 0;
    }
}
"""),
        ("guarded_hardware_buffer_get_id", False, """
package org.ombrine.test;
import android.hardware.HardwareBuffer;
import android.os.Build;
class Case {
    long f(HardwareBuffer hb) {
        if (Build.VERSION.SDK_INT >= 34) return hb.getId();
        return 0;
    }
}
"""),
        ("too_low_guard_surface_lifecycle", True, """
package org.ombrine.test;
import android.os.Build;
import android.view.SurfaceView;
class Case {
    void f(SurfaceView v) {
        if (Build.VERSION.SDK_INT >= 33) {
            v.setSurfaceLifecycle(SurfaceView.SURFACE_LIFECYCLE_FOLLOWS_ATTACHMENT);
        }
    }
}
"""),
        ("guarded_surface_lifecycle", False, """
package org.ombrine.test;
import android.os.Build;
import android.view.SurfaceView;
class Case {
    void f(SurfaceView v) {
        if (Build.VERSION.SDK_INT >= 34) {
            v.setSurfaceLifecycle(SurfaceView.SURFACE_LIFECYCLE_FOLLOWS_ATTACHMENT);
        }
    }
}
"""),
        ("unguarded_inherited_activity_get_display", True, """
package org.ombrine.test;
import android.app.Activity;
import android.view.Display;
class Case extends Activity {
    Display f() { return getDisplay(); }
}
"""),
        ("guarded_early_return_get_display", False, """
package org.ombrine.test;
import android.app.Activity;
import android.os.Build;
import android.view.Display;
class Case extends Activity {
    @SuppressWarnings("deprecation")
    Display f() {
        if (Build.VERSION.SDK_INT < 30) return getWindowManager().getDefaultDisplay();
        return getDisplay();
    }
}
"""),
        ("unguarded_java_stdlib_api33", True, """
package org.ombrine.test;
class Case {
    boolean f(String s) { return s.isBlank(); }
}
"""),
        ("unguarded_anonymous_api33_interface", True, """
package org.ombrine.test;
import android.app.Activity;
class Case extends Activity {
    void f() {
        getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
            android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,
            new android.window.OnBackInvokedCallback() { public void onBackInvoked() {} });
    }
}
"""),
        ("guarded_anonymous_api33_interface", False, """
package org.ombrine.test;
import android.app.Activity;
import android.os.Build;
class Case extends Activity {
    void f() {
        if (Build.VERSION.SDK_INT >= 33) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,
                new android.window.OnBackInvokedCallback() { public void onBackInvoked() {} });
        }
    }
}
"""),
        ("unguarded_inlined_constant", True, """
package org.ombrine.test;
import android.media.MediaCodecInfo;
class Case {
    boolean f(MediaCodecInfo.CodecCapabilities cc) {
        return cc.isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_LowLatency);
    }
}
"""),
        ("guarded_inlined_constant", False, """
package org.ombrine.test;
import android.media.MediaCodecInfo;
import android.os.Build;
class Case {
    boolean f(MediaCodecInfo.CodecCapabilities cc) {
        return Build.VERSION.SDK_INT >= 30
            && cc.isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_LowLatency);
    }
}
"""),
        ("unguarded_api30_field_type", True, """
package org.ombrine.test;
import android.view.WindowInsetsController;
class Case {
    WindowInsetsController ctl;
}
"""),
    ]
    failed = 0
    for name, expect_violation, source in cases:
        cdir = work_dir / name
        sdir = cdir / "src"
        odir = cdir / "classes"
        sdir.mkdir(parents=True, exist_ok=True)
        jfile = sdir / "Case.java"
        jfile.write_text(source, encoding="utf-8")
        compile_java([jfile], android_jar, odir)
        _obs, viols = check_classes(odir, sdir, api_db, 29, verbose=False)
        got = len(viols) > 0
        if got != expect_violation:
            failed += 1
            print(f"SELF-TEST FAIL {name}: expected violation={expect_violation}, got {len(viols)}: {viols}", file=sys.stderr)
    if failed:
        return 1
    print(f"ok check-api self-test ({len(cases)} cases)")
    return 0


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    repo_root = Path(__file__).resolve().parent.parent
    ap.add_argument("--manifest", default=str(repo_root / "android/shell/AndroidManifest.xml"))
    ap.add_argument("--src", default=str(repo_root / "android/shell/src"))
    ap.add_argument("--classes", default="", help="Pre-compiled .class directory (skips javac)")
    ap.add_argument("--work", default="", help="Working directory when compiling")
    ap.add_argument("--sdk", default=os.environ.get("ANDROID_SDK", ""))
    ap.add_argument("--platform", default=os.environ.get("PLATFORM", ""))
    ap.add_argument("--self-test", action="store_true", help="Run synthetic guard tests")
    ap.add_argument("--verbose", action="store_true", help="Print all API > minSdk references")
    args = ap.parse_args()

    if not args.sdk:
        print("check-api: set --sdk or ANDROID_SDK", file=sys.stderr)
        return 2

    plat = find_platform(args.sdk, args.platform)
    android_jar = plat / "android.jar"
    api_xml = plat / "data" / "api-versions.xml"
    min_sdk = read_min_sdk(args.manifest)
    api_db = ApiDatabase(api_xml, min_sdk)

    work = Path(args.work) if args.work else (Path(os.environ.get("TMPDIR", str(repo_root / "android/out"))) / "check-api")

    if args.self_test:
        rc = run_self_test(android_jar, api_db, work / "selftest")
        if rc != 0:
            return rc

    if args.classes:
        classes_dir = Path(args.classes)
    else:
        classes_dir = work / "classes"
        java_files = list(Path(args.src).rglob("*.java"))
        compile_java(java_files, android_jar, classes_dir)

    observed, violations = check_classes(classes_dir, args.src, api_db, min_sdk, verbose=args.verbose)

    if args.verbose:
        print(f"API > {min_sdk} references ({len(observed)}) against {plat.name}:")
        for req, sfile, ln, where, sym, g in observed:
            status = "OK" if req <= (g, 0) else "UNGUARDED"
            print(f"  [{status}] {sfile}:{ln} ({where}): {sym} requires API {fmt_api(req)}, guaranteed >= {g}")

    if violations:
        print(f"FAIL: {len(violations)} unguarded API > {min_sdk} reference(s):", file=sys.stderr)
        for req, sfile, ln, where, sym, g in violations:
            print(f"  {sfile}:{ln} ({where}): {sym} requires API {fmt_api(req)}, only guaranteed >= {g}", file=sys.stderr)
        return 1

    print(f"ok check-api: 0 unguarded API > {min_sdk} references ({len(observed)} guarded, {plat.name})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
