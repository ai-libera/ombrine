package org.ombrine.browser;

import android.content.Context;
import android.graphics.Rect;
import android.os.Bundle;
import android.text.SpannableString;
import android.text.style.ClickableSpan;
import android.view.MotionEvent;
import android.view.View;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityManager;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityNodeProvider;

import java.nio.BufferUnderflowException;
import java.nio.charset.StandardCharsets;
import java.text.BreakIterator;
import java.util.List;

import static android.view.accessibility.AccessibilityEvent.*;
import static android.view.accessibility.AccessibilityNodeInfo.*;

/** Virtual descendants of the Go surface. All queries are local to the UI thread. */
final class BrowserAccessibility extends AccessibilityNodeProvider
        implements AccessibilityManager.AccessibilityStateChangeListener {
    private final GoView view;
    private final Shell shell;
    private final AccessibilityManager manager;
    private static int serial;
    private int session, focused, hovered;
    private AXTree tree = new AXTree();

    BrowserAccessibility(GoView view, Shell shell) {
        this.view = view;
        this.shell = shell;
        manager = (AccessibilityManager) view.getContext().getSystemService(Context.ACCESSIBILITY_SERVICE);
    }

    void attach() {
        manager.addAccessibilityStateChangeListener(this);
        connected();
    }

    void detach() {
        manager.removeAccessibilityStateChangeListener(this);
        onAccessibilityStateChanged(false);
    }

    void connected() {
        if (view.isAttachedToWindow()) onAccessibilityStateChanged(manager.isEnabled());
    }

    boolean enabled() { return session != 0; }

    private Wire.Enc header() { return new Wire.Enc().u32(AXTree.VERSION).u32(session); }

    @Override public void onAccessibilityStateChanged(boolean on) {
        if (!on && !enabled()) return;
        tree = new AXTree();
        focused = hovered = 0;
        session = on ? ++serial : 0;
        shell.send(Wire.S_AX_ENABLE, header().done());
    }

    void update(byte[] payload) {
        if (!enabled()) return;
        Wire.Dec d = new Wire.Dec(payload);
        AXTree old = tree;
        try {
            if (d.u32() != AXTree.VERSION || d.u32() != session) return;
            tree = old.apply(d);
        } catch (IllegalArgumentException | BufferUnderflowException invalid) {
            connected(); // ask for a fresh snapshot
            return;
        }
        shell.send(Wire.S_AX_ACK, header().done());
        if (!tree.nodes.containsKey(focused)) {
            event(old.nodes.get(focused), TYPE_VIEW_ACCESSIBILITY_FOCUS_CLEARED, null);
            focused = 0;
        }
        if (!tree.nodes.containsKey(hovered)) hovered = 0;
        AccessibilityEvent change = AccessibilityEvent.obtain(TYPE_WINDOW_CONTENT_CHANGED);
        change.setContentChangeTypes(CONTENT_CHANGE_TYPE_SUBTREE);
        view.sendAccessibilityEventUnchecked(change);
        AXTree.Node n = tree.nodes.get(tree.focus);
        if (old.focus != tree.focus) event(n, TYPE_VIEW_FOCUSED, null);
        if (n != null && n.editable() && !n.password) {
            AXTree.Node prev = old.nodes.get(n.id);
            if (prev != null && !n.value.equals(prev.value)) event(n, TYPE_VIEW_TEXT_CHANGED, prev.value);
            if (n.start >= 0 && n.end >= 0 && (prev == null || prev.start != n.start || prev.end != n.end))
                event(n, TYPE_VIEW_TEXT_SELECTION_CHANGED, null);
        }
        for (AXTree.Notice notice : tree.notices)
            event(tree.nodes.get(notice.id), notice.scroll ? TYPE_VIEW_SCROLLED : TYPE_ANNOUNCEMENT, notice.text);
    }

    private void event(AXTree.Node n, int type, String extra) {
        if (n == null || !manager.isEnabled() || view.getParent() == null) return;
        AccessibilityEvent e = AccessibilityEvent.obtain(type);
        e.setSource(view, n.id);
        e.setPackageName(view.getContext().getPackageName());
        e.setClassName(n.className());
        e.setEnabled(!n.state(11));
        e.setPassword(n.password);
        if (!n.password) {
            if (type == TYPE_ANNOUNCEMENT) e.getText().add(extra.isEmpty() ? n.name : extra);
            else if (n.editable()) e.getText().add(n.value);
            else e.getText().add(n.name);
            if (type == TYPE_VIEW_TEXT_SELECTION_CHANGED) {
                e.setFromIndex(n.start);
                e.setToIndex(n.end);
                e.setItemCount(n.value.length());
            } else if (type == TYPE_VIEW_TEXT_CHANGED) {
                e.setBeforeText(extra);
                e.setFromIndex(0);
                e.setRemovedCount(extra.length());
                e.setAddedCount(n.value.length());
            }
        }
        view.getParent().requestSendAccessibilityEvent(view, e);
    }

    @Override public AccessibilityNodeInfo findFocus(int kind) {
        int id = kind == FOCUS_ACCESSIBILITY ? focused : tree.focus;
        return id == 0 ? null : createAccessibilityNodeInfo(id);
    }

    @Override public AccessibilityNodeInfo createAccessibilityNodeInfo(int id) {
        AccessibilityNodeInfo info;
        if (id == HOST_VIEW_ID) {
            info = AccessibilityNodeInfo.obtain(view);
            view.onInitializeAccessibilityNodeInfo(info);
            info.setFocusable(false);
            info.setFocused(false);
        } else {
            AXTree.Node n = tree.nodes.get(id);
            if (n == null) return null;
            info = AccessibilityNodeInfo.obtain(view, id);
            info.setPackageName(view.getContext().getPackageName());
            info.setClassName(n.className());
            AXTree.Node parent = tree.nodes.get(n.parent);
            Rect r = new Rect(n.left, n.top, n.right, n.bottom);
            if (parent == null) info.setParent(view);
            else {
                info.setParent(view, parent.id);
                r.offset(-parent.left, -parent.top);
            }
            info.setBoundsInParent(r);
            int[] xy = new int[2];
            view.getLocationOnScreen(xy);
            r.set(n.left, n.top, n.right, n.bottom);
            r.offset(xy[0], xy[1]);
            info.setBoundsInScreen(r);
            info.setVisibleToUser(view.isShown());
            populate(info, n);
        }
        List<Integer> children = tree.children.get(id == HOST_VIEW_ID ? 0 : id);
        if (children != null) for (int child : children) info.addChild(view, child);
        return info;
    }

    private void populate(AccessibilityNodeInfo i, AXTree.Node n) {
        i.setEnabled(!n.state(11));
        i.setFocusable(n.state(0) || n.can(1));
        i.setFocused(tree.focus == n.id);
        i.setAccessibilityFocused(focused == n.id);
        i.addAction(focused == n.id ? ACTION_CLEAR_ACCESSIBILITY_FOCUS : ACTION_ACCESSIBILITY_FOCUS);
        i.setCheckable(n.state(2) || n.state(5));
        i.setChecked(n.state(3) || n.state(6));
        i.setSelected(n.state(10));
        i.setContentInvalid(n.state(14));
        i.setEditable(n.editable() && !n.state(12));
        i.setMultiLine(n.state(17));
        i.setPassword(n.password);
        i.setHeading(n.role.equals("heading") || n.role.endsWith("header"));
        i.setClickable(n.can(0));
        i.setLongClickable(n.can(7));
        i.setScrollable(n.scrollable());
        if (n.can(0)) i.addAction(ACTION_CLICK);
        if (n.can(1)) i.addAction(ACTION_FOCUS);
        if (n.can(7)) i.addAction(ACTION_LONG_CLICK);
        if (n.can(3)) i.addAction(n.state(7) ? ACTION_COLLAPSE : ACTION_EXPAND);
        if (n.scrollable()) {
            i.addAction(ACTION_SCROLL_FORWARD);
            i.addAction(ACTION_SCROLL_BACKWARD);
        }
        if (n.range && Float.isFinite(n.min) && Float.isFinite(n.max) && n.min <= n.now && n.now <= n.max)
            i.setRangeInfo(RangeInfo.obtain(RangeInfo.RANGE_TYPE_FLOAT, n.min, n.max, n.now));
        if (n.rows > 0 && n.cols > 0)
            i.setCollectionInfo(CollectionInfo.obtain(n.rows, n.cols, false));
        if (n.row >= 0 && n.col >= 0 && n.rowSpan > 0 && n.colSpan > 0)
            i.setCollectionItemInfo(CollectionItemInfo.obtain(n.row, n.rowSpan, n.col, n.colSpan, i.isHeading()));
        String label = n.name;
        if (!n.description.isEmpty()) label = label.isEmpty() ? n.description : label + ", " + n.description;
        if (n.editable() || n.password) {
            i.setHintText(label);
            i.setShowingHintText(n.value.isEmpty());
            if (n.password) i.setContentDescription(label);
            else i.setText(n.value.isEmpty() ? label : n.value);
            if (n.can(2)) i.addAction(ACTION_SET_TEXT);
            if (!n.password && n.can(2)) {
                if (n.start >= 0 && n.end >= 0) i.setTextSelection(n.start, n.end);
                i.addAction(ACTION_SET_SELECTION);
                i.addAction(ACTION_NEXT_AT_MOVEMENT_GRANULARITY);
                i.addAction(ACTION_PREVIOUS_AT_MOVEMENT_GRANULARITY);
                i.setMovementGranularities(MOVEMENT_GRANULARITY_CHARACTER | MOVEMENT_GRANULARITY_WORD);
            }
        } else if (n.role.equals("image")) i.setContentDescription(label);
        else if (n.role.equals("link") && !label.isEmpty()) {
            SpannableString link = new SpannableString(label);
            link.setSpan(new ClickableSpan() {
                @Override public void onClick(View widget) { performAction(n.id, ACTION_CLICK, null); }
            }, 0, label.length(), 0);
            i.setText(link);
        } else {
            // TalkBack gives a content description precedence over the label.
            String text = n.controlText(label);
            if (!text.isEmpty()) i.setText(text);
        }
    }

    private boolean send(int id, int op, int start, int end, String value) {
        return shell.send(Wire.S_AX_ACTION, header().u32(id).u32(op).u32(start).u32(end).str(value).done());
    }

    @Override public boolean performAction(int id, int action, Bundle args) {
        if (id == HOST_VIEW_ID) return view.performAccessibilityAction(action, args);
        AXTree.Node n = tree.nodes.get(id);
        if (n == null) return false;
        int op;
        switch (action) {
            case ACTION_ACCESSIBILITY_FOCUS:
                if (focused == id) return false;
                event(tree.nodes.get(focused), TYPE_VIEW_ACCESSIBILITY_FOCUS_CLEARED, null);
                focused = id;
                view.invalidate();
                event(n, TYPE_VIEW_ACCESSIBILITY_FOCUSED, null);
                if (n.can(5)) send(id, 7, 0, 0, "");
                return true;
            case ACTION_CLEAR_ACCESSIBILITY_FOCUS:
                if (focused != id) return false;
                focused = 0;
                view.invalidate();
                event(n, TYPE_VIEW_ACCESSIBILITY_FOCUS_CLEARED, null);
                return true;
            case ACTION_CLICK: if (!n.can(0)) return false; op = 1; break;
            case ACTION_FOCUS: if (!n.can(1)) return false; op = 2; break;
            case ACTION_LONG_CLICK: if (!n.can(7)) return false; op = 13; break;
            case ACTION_EXPAND: case ACTION_COLLAPSE:
                if (!n.can(3)) return false;
                op = action == ACTION_EXPAND ? 9 : 10;
                break;
            case ACTION_SCROLL_FORWARD: case ACTION_SCROLL_BACKWARD:
                if (!n.scrollable()) return false;
                op = action == ACTION_SCROLL_FORWARD ? 101 : 102;
                break;
            case ACTION_SET_TEXT:
                if (!n.can(2) || args == null) return false;
                CharSequence text = args.getCharSequence(ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE);
                if (text == null) text = "";
                if (text.length() > 8192 || text.toString().getBytes(StandardCharsets.UTF_8).length > 8192) return false;
                return send(id, 4, 0, 0, text.toString());
            case ACTION_SET_SELECTION: case ACTION_NEXT_AT_MOVEMENT_GRANULARITY:
            case ACTION_PREVIOUS_AT_MOVEMENT_GRANULARITY:
                return selection(n, action, args);
            default: return false;
        }
        if (!send(id, op, 0, 0, "")) return false;
        if (action == ACTION_CLICK) event(n, TYPE_VIEW_CLICKED, null);
        return true;
    }

    private boolean selection(AXTree.Node n, int action, Bundle args) {
        if (args == null || n.password || !n.can(2)) return false;
        int start, end, pos = -1, granularity = 0;
        if (action == ACTION_SET_SELECTION) {
            start = args.getInt(ACTION_ARGUMENT_SELECTION_START_INT, -1);
            end = args.getInt(ACTION_ARGUMENT_SELECTION_END_INT, -1);
        } else {
            granularity = args.getInt(ACTION_ARGUMENT_MOVEMENT_GRANULARITY_INT);
            BreakIterator it;
            if (granularity == MOVEMENT_GRANULARITY_CHARACTER) it = BreakIterator.getCharacterInstance();
            else if (granularity == MOVEMENT_GRANULARITY_WORD) it = BreakIterator.getWordInstance();
            else return false;
            it.setText(n.value);
            boolean next = action == ACTION_NEXT_AT_MOVEMENT_GRANULARITY;
            pos = n.end >= 0 ? n.end : next ? 0 : n.value.length();
            end = next ? it.following(pos) : it.preceding(pos);
            start = args.getBoolean(ACTION_ARGUMENT_EXTEND_SELECTION_BOOLEAN) ? (n.start >= 0 ? n.start : pos) : end;
        }
        int a = n.runes(start), b = n.runes(end);
        if (a < 0 || b < 0 || !send(n.id, 5, a, b, "")) return false;
        if (pos >= 0 && view.getParent() != null) {
            AccessibilityEvent e = AccessibilityEvent.obtain(TYPE_VIEW_TEXT_TRAVERSED_AT_MOVEMENT_GRANULARITY);
            e.setSource(view, n.id);
            e.setPackageName(view.getContext().getPackageName());
            e.setClassName(n.className());
            e.setAction(action);
            e.setMovementGranularity(granularity);
            e.setFromIndex(Math.min(pos, end));
            e.setToIndex(Math.max(pos, end));
            e.getText().add(n.value);
            view.getParent().requestSendAccessibilityEvent(view, e);
        }
        return true;
    }

    boolean hover(MotionEvent e) {
        if (!enabled() || !manager.isTouchExplorationEnabled()) return false;
        int id = 0;
        if (e.getActionMasked() != MotionEvent.ACTION_HOVER_EXIT) {
            float x = e.getX(), y = e.getY();
            id = tree.hit(x, y);
        }
        if (id != hovered) {
            event(tree.nodes.get(id), TYPE_VIEW_HOVER_ENTER, null);
            event(tree.nodes.get(hovered), TYPE_VIEW_HOVER_EXIT, null);
            hovered = id;
        }
        return true;
    }
}
