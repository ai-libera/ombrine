package org.ombrine.browser;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** UI-thread snapshot. Validate a whole delta before publishing any nodes. */
final class AXTree {
    static final int VERSION = 2;
    final Map<Integer, Node> nodes = new LinkedHashMap<>();
    final Map<Integer, List<Integer>> children = new HashMap<>();
    final List<Notice> notices = new ArrayList<>();
    int focus;

    static int count(Wire.Dec d, int limit) {
        int n = d.u32();
        if (n < 0 || n > limit) throw new IllegalArgumentException();
        return n;
    }

    static final class Node {
        final int id, parent, actions, left, top, right, bottom, start, end;
        final int rows, cols, row, col, rowSpan, colSpan;
        final long states;
        final String role, name, description, value;
        final boolean password, range;
        final float min, max, now;

        Node(Wire.Dec d) {
            id = d.u32();
            parent = d.u32();
            role = d.str(64);
            name = d.str(1024);
            String desc = d.str(1024), text = d.str(8192);
            states = ((long) d.u32() << 32) | (d.u32() & 0xffffffffL);
            actions = d.u32();
            left = d.u32();
            top = d.u32();
            right = d.u32();
            bottom = d.u32();
            int a = d.u32(), b = d.u32();
            rows = d.u32();
            cols = d.u32();
            row = d.u32();
            col = d.u32();
            rowSpan = d.u32();
            colSpan = d.u32();
            password = d.u32() != 0 || state(30);
            range = d.u32() != 0;
            min = Float.intBitsToFloat(d.u32());
            max = Float.intBitsToFloat(d.u32());
            now = Float.intBitsToFloat(d.u32());
            description = password ? "" : desc;
            value = password ? "" : text;
            start = offset(a);
            end = offset(b);
        }

        String controlText(String label) {
            if (value.isEmpty() || value.equals(label)) return label;
            return label.isEmpty() ? value : label + ", " + value;
        }

        boolean state(int bit) { return (states & (1L << bit)) != 0; }
        boolean can(int bit) { return (actions & (1 << bit)) != 0; }
        boolean editable() { return state(15) || can(2); }
        boolean scrollable() {
            return can(4) || role.equals("RootWebArea") || role.equals("tablist") || role.equals("menu");
        }

        private int offset(int runes) {
            if (password || runes < 0 || runes > value.codePointCount(0, value.length())) return -1;
            return value.offsetByCodePoints(0, runes);
        }

        int runes(int offset) {
            if (offset < 0 || offset > value.length() ||
                    (offset < value.length() && Character.isLowSurrogate(value.charAt(offset)))) return -1;
            return value.codePointCount(0, offset);
        }

        String className() {
            if (editable()) return "android.widget.EditText";
            switch (role) {
                case "button": case "tab": case "menuitem": case "ToggleButton": return "android.widget.Button";
                case "textbox": case "searchbox": return "android.widget.EditText";
                case "checkbox": case "menuitemcheckbox": return "android.widget.CheckBox";
                case "radio": case "menuitemradio": return "android.widget.RadioButton";
                case "switch": return "android.widget.Switch";
                case "slider": return "android.widget.SeekBar";
                case "progressbar": return "android.widget.ProgressBar";
                case "list": case "listbox": case "tablist": case "menu": return "android.widget.ListView";
                case "RootWebArea": case "WebView": return "android.webkit.WebView";
                case "image": return "android.widget.ImageView";
                case "table": case "grid": return "android.widget.GridView";
                case "toolbar": return "android.widget.Toolbar";
                case "link": case "heading": case "StaticText": return "android.widget.TextView";
                default: return "android.view.View";
            }
        }
    }

    static final class Notice {
        final int id;
        final boolean scroll;
        final String text;
        Notice(Wire.Dec d) {
            id = d.u32();
            scroll = d.u32() != 0;
            text = d.str(1024);
        }
    }

    int hit(float x, float y) {
        Node hit = null;
        for (Node n : nodes.values()) {
            if (n.role.equals("window") || n.role.equals("WebView") || n.role.equals("RootWebArea")) continue;
            if (x >= n.left && x < n.right && y >= n.top && y < n.bottom &&
                    (n.can(0) || n.editable() || !n.name.isEmpty())) hit = n;
        }
        if (hit == null) return 0;
        // A text run can sit several wrappers inside its link or button.
        Node n = hit;
        for (int left = nodes.size(); n != null && left > 0; left--) {
            if (n.can(0) || n.editable()) return n.id;
            n = nodes.get(n.parent);
        }
        return hit.id;
    }

    AXTree apply(Wire.Dec d) {
        AXTree next = new AXTree();
        next.focus = d.u32();
        int[] order = new int[count(d, 1024)];
        for (int i = 0; i < order.length; i++) order[i] = d.u32();
        Map<Integer, Node> changes = new HashMap<>();
        for (int i = count(d, order.length); i > 0; i--) {
            Node n = new Node(d);
            if (changes.put(n.id, n) != null) throw new IllegalArgumentException();
        }
        for (int id : order) {
            Node n = changes.remove(id);
            if (n == null) n = nodes.get(id);
            if (id <= 0 || n == null || (n.parent != 0 && !next.nodes.containsKey(n.parent)) ||
                    next.nodes.put(id, n) != null) throw new IllegalArgumentException();
            List<Integer> siblings = next.children.get(n.parent);
            if (siblings == null) {
                siblings = new ArrayList<>();
                next.children.put(n.parent, siblings);
            }
            siblings.add(id);
        }
        for (int i = count(d, 8); i > 0; i--) next.notices.add(new Notice(d));
        if (!d.finished() || !changes.isEmpty()) throw new IllegalArgumentException();
        return next;
    }
}
