package org.ombrine.browser;

import java.util.Arrays;

/** Host JDK test. The browser's item IDs can exceed a Java int. */
public final class DownloadActionTest {
    public static void main(String[] args) {
        DownloadService.Result result = new DownloadService.Result();
        result.replace("4294967296");
        if (result.take("1") || !result.take("4294967296") || result.take("4294967296")) {
            throw new AssertionError("consume only the tapped failure, once");
        }
        result.replace("2");
        result.replace("");
        if (result.take("2") || result.take("")) throw new AssertionError("keep newer result");
        byte[] cancel = Wire.downloadAction(1, 2, "4294967296");
        if (!Arrays.equals(cancel, new byte[]{
                0,0,0,1, 0,0,0,2, 0,0,0,10, '4','2','9','4','9','6','7','2','9','6'})) {
            throw new AssertionError("private cancel");
        }
        byte[] suspend = Wire.downloadAction(0, 5, "");
        if (!Arrays.equals(suspend, new byte[]{0,0,0,0, 0,0,0,5, 0,0,0,0})) {
            throw new AssertionError("suspend");
        }
    }
}
