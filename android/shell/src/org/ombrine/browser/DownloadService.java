package org.ombrine.browser;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;
import android.util.Log;

import org.json.JSONException;
import org.json.JSONObject;

/** Keeps the existing browser transfers alive. All state belongs to the main thread. */
public final class DownloadService extends Service {
    private static final String CHANNEL = "downloads";
    static final String OPEN = "org.ombrine.browser.DOWNLOADS";
    private static final int RUNNING = 0x6f70, RESULT = 0x6f71;
    private static final JSONObject[] active = new JSONObject[2];
    private static DownloadService service;
    private static boolean starting, expired;
    private static Notification pending, awaitingPermission;
    private static final Result resultSlot = new Result();

    // A delayed Retry must not clear a newer result.
    static final class Result {
        private String retry = "";

        void replace(String id) { retry = id; }

        boolean take(String id) {
            if (retry.isEmpty() || !retry.equals(id)) return false;
            retry = "";
            return true;
        }
    }

    static void clearRetry(Shell shell, String id) {
        if (!resultSlot.take(id)) return;
        awaitingPermission = null;
        try { shell.app.getSystemService(NotificationManager.class).cancel(RESULT); }
        catch (RuntimeException e) { Log.w(Shell.TAG, "cannot clear download failure", e); }
    }

    static void update(Shell shell, String json) {
        try {
            JSONObject s = new JSONObject(json);
            int scope = s.getBoolean("Private") ? 1 : 0;
            active[scope] = s.getInt("Count") > 0 ? s : null;
            boolean result = scope == 0 && !s.optString("Result").isEmpty();
            if (active[scope] != null || result) {
                if (shell.act != null) shell.act.askNotificationPermission();
                NotificationManager nm = shell.app.getSystemService(NotificationManager.class);
                if (nm.getNotificationChannel(CHANNEL) == null) {
                    nm.createNotificationChannel(new NotificationChannel(CHANNEL,
                            s.getString("Title"), NotificationManager.IMPORTANCE_LOW));
                }
                if (result) {
                    int icon = s.optBoolean("Failed") ? android.R.drawable.stat_notify_error
                            : android.R.drawable.stat_sys_download_done;
                    Notification.Builder b = base(shell, s, icon)
                            .setContentTitle(s.getString("Result")).setContentText(s.getString("ResultName"))
                            .setAutoCancel(true);
                    if (!s.optString("Retry").isEmpty()) {
                        b.addAction(new Notification.Action.Builder(null, s.optString("Retry"),
                                shell.downloadIntent(s.optString("RetryID"))).build());
                    }
                    resultSlot.replace(s.optString("RetryID"));
                    awaitingPermission = null;
                    if (nm.areNotificationsEnabled()) nm.notify(RESULT, b.build());
                    else if (shell.act != null && shell.act.requestingNotifications) awaitingPermission = b.build();
                }
            }
            refresh(shell);
        } catch (JSONException | RuntimeException e) {
            Log.w(Shell.TAG, "download notification unavailable", e);
        }
    }

    private static Notification.Builder base(Shell shell, JSONObject s, int icon) {
        Notification generic = new Notification.Builder(shell.app, CHANNEL)
                .setSmallIcon(icon).setContentTitle(s.optString("Title")).build();
        return new Notification.Builder(shell.app, CHANNEL).setSmallIcon(icon)
                .setVisibility(Notification.VISIBILITY_PRIVATE).setPublicVersion(generic)
                .setContentIntent(shell.downloadIntent(""));
    }

    private static Notification.Action action(Shell shell, JSONObject s, String label, int code) {
        String id = s.optString("ID");
        int scope = s.optBoolean("Private") ? 1 : 0;
        Intent intent = new Intent(shell.app, NotifyReceiver.class)
                .setAction("download." + scope + "." + code + "." + id)
                .putExtra("scope", scope).putExtra("code", code).putExtra("id", id);
        return new Notification.Action.Builder(null, label,
                PendingIntent.getBroadcast(shell.app, 0, intent, PendingIntent.FLAG_IMMUTABLE)).build();
    }

    private static void refresh(Shell shell) {
        JSONObject s = active[0] != null ? active[0] : active[1];
        if (s == null || expired) {
            if (service != null) service.finish();
            return;
        }
        int count = s.optInt("Count") + (active[0] != null && active[1] != null ? active[1].optInt("Count") : 0);
        String title = s.optString("Name");
        if (title.isEmpty()) title = s.optString("Title");
        int percent = s.optInt("Percent", -1);
        Notification.Builder b = base(shell, s, android.R.drawable.stat_sys_download).setOngoing(true).setOnlyAlertOnce(true)
                .setContentTitle(title).setContentText((count > 1 ? "(" + count + ") · " : "") + s.optString("Progress"))
                .setProgress(100, Math.max(0, percent), percent < 0);
        if (Build.VERSION.SDK_INT >= 31) b.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE);
        if (!s.optString("Pause").isEmpty()) b.addAction(action(shell, s, s.optString("Pause"), 1));
        b.addAction(action(shell, s, s.optString("Cancel"), 2));
        pending = b.build();
        if (service != null) {
            shell.app.getSystemService(NotificationManager.class).notify(RUNNING, pending);
        } else if (!starting) {
            shell.app.startForegroundService(new Intent(shell.app, DownloadService.class));
            starting = true;
        }
    }

    static void permissionResult(Shell shell, boolean granted) {
        Notification result = awaitingPermission;
        awaitingPermission = null;
        if (granted && result != null) {
            try { shell.app.getSystemService(NotificationManager.class).notify(RESULT, result); }
            catch (RuntimeException e) { Log.w(Shell.TAG, "download result unavailable", e); }
        }
    }

    static void reset() {
        resultSlot.replace("");
        awaitingPermission = null;
        active[0] = active[1] = null;
        if (service != null) service.finish();
    }

    static void resumed(Shell shell) {
        expired = false;
        shell.downloadAction(0, 6, "");
        shell.downloadAction(1, 6, "");
        try { refresh(shell); }
        catch (RuntimeException e) { Log.w(Shell.TAG, "download service unavailable", e); }
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        starting = false;
        try {
            // Even a transfer which finished during start must promote promptly.
            if (pending != null) {
                startForeground(RUNNING, pending, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
                service = this;
            }
            if (pending == null || expired || (active[0] == null && active[1] == null)) finish();
        } catch (RuntimeException e) {
            Log.w(Shell.TAG, "download service unavailable", e);
            finish();
        }
        return START_NOT_STICKY;
    }

    @Override public void onTimeout(int startId, int type) {
        expired = true;
        finish();
        Shell shell = Shell.get(this);
        shell.downloadAction(0, 5, "");
        shell.downloadAction(1, 5, "");
        if (active[0] != null) {
            JSONObject s = active[0];
            try {
                resultSlot.replace("");
                awaitingPermission = null;
                getSystemService(NotificationManager.class).notify(RESULT, base(shell, s, android.R.drawable.ic_media_pause)
                        .setContentTitle(s.optString("Stopped")).setAutoCancel(true).build());
            } catch (RuntimeException e) { Log.w(Shell.TAG, "download timeout", e); }
        }
    }

    private void finish() {
        service = null;
        pending = null;
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
    }

    @Override public void onDestroy() {
        if (service == this) service = null;
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
