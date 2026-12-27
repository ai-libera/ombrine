package org.ombrine.browser;

import java.nio.BufferUnderflowException;
import java.util.Arrays;

/** Host-JDK tests, with android.jar on the compile class path. */
public final class AXTreeTest {
    private static void check(boolean ok) {
        if (!ok) throw new AssertionError();
    }

    private static void record(Wire.Enc e, int id, int parent, String role, boolean password) {
        record(e, id, parent, role, password, "Name", "a😀b", 1);
    }

    private static void record(Wire.Enc e, int id, int parent, String role, boolean password,
                               String name, String value, int actions) {
        e.u32(id).u32(parent).str(role).str(name).str("description").str(value)
                .u32(0).u32(0).u32(actions).u32(0).u32(0).u32(30).u32(50).u32(1).u32(2);
        for (int i = 0; i < 6; i++) e.u32(0);
        e.u32(password ? 1 : 0).u32(0).u32(0).u32(0).u32(0);
    }

    private static void reject(AXTree tree, byte[] input) {
        try {
            tree.apply(new Wire.Dec(input));
            throw new AssertionError("accepted malformed delta");
        } catch (IllegalArgumentException | BufferUnderflowException expected) {
            // Previous snapshot must remain intact.
        }
    }

    private static void control(String role, String label, String value) {
        Wire.Enc e = new Wire.Enc();
        record(e, 1, 0, role, false, label, value, 0);
        AXTree.Node node = new AXTree.Node(new Wire.Dec(e.done()));
        String text = node.controlText(node.name);
        if (!text.equals(label + ", " + value)) throw new AssertionError(role + " spoke " + text);
    }

    private static void hover() {
        AXTree tree = new AXTree();
        String[] roles = {"window", "WebView", "RootWebArea", "button", "generic", "StaticText"};
        for (int i = 0; i < roles.length; i++) {
            Wire.Enc e = new Wire.Enc();
            record(e, i + 1, i, roles[i], false, "Title", "", i == 3 ? 1 : 0);
            tree.nodes.put(i + 1, new AXTree.Node(new Wire.Dec(e.done())));
            if (i == 2) check(tree.hit(5, 5) == 0);
        }
        check(tree.hit(5, 5) == 4);
    }

    public static void main(String[] args) {
        hover();
        control("slider", "Volume", "50");
        control("combobox", "Country", "France");
        Wire.Enc e = new Wire.Enc().u32(2).u32(3).u32(1).u32(2).u32(3).u32(3);
        record(e, 1, 0, "RootWebArea", false);
        record(e, 2, 1, "textbox", false);
        record(e, 3, 1, "textbox", true);
        byte[] full = e.u32(0).done();
        AXTree tree = new AXTree().apply(new Wire.Dec(full));
        check(tree.children.get(1).equals(Arrays.asList(2, 3)));
        AXTree.Node field = tree.nodes.get(2);
        check(field.start == 1 && field.end == 3 && field.runes(3) == 2 && field.runes(2) == -1);
        check(field.className().equals("android.widget.EditText"));
        AXTree.Node password = tree.nodes.get(3);
        check(password.value.isEmpty() && password.description.isEmpty() && password.start == -1);
        for (int n = 0; n < full.length; n++) reject(tree, Arrays.copyOf(full, n));
        reject(tree, new Wire.Enc().u32(0).u32(1025).done());
        reject(tree, new Wire.Enc().u32(0).u32(1).u32(2).u32(0).u32(0).done());
        e = new Wire.Enc().u32(0).u32(2).u32(1).u32(2).u32(1);
        record(e, 2, 1, "button", false);
        AXTree next = tree.apply(new Wire.Dec(e.u32(0).done()));
        check(next.nodes.get(1) == tree.nodes.get(1) && next.nodes.get(2).className().equals("android.widget.Button"));
        check(!next.nodes.containsKey(3) && tree.nodes.size() == 3);
        System.out.println("AXTreeTest passed, rejected " + full.length + " truncated payloads");
    }
}
