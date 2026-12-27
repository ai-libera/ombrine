package org.ombrine.browser;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** Tells the browser that the user dismissed one of its notifications. */
public final class NotifyReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent it) {
        int code = it.getIntExtra("code", 0);
        if (code == 1 || code == 2) {
            Shell.get(c).downloadAction(it.getIntExtra("scope", 0), code, it.getStringExtra("id"));
            return;
        }
        int id = it.getIntExtra("notification", 0);
        if (id != 0) Shell.get(c).notificationEvent(id, 2);
    }
}
