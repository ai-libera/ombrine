package org.ombrine.browser;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.os.Build;
import android.os.Bundle;

import java.nio.ByteBuffer;
import java.util.ArrayList;
import java.util.HashMap;

// All state belongs to the main thread. A permission dialog can pause
// the activity, so keep the requests but detach every sensor on pause.
final class Locations {
    static final int REQUEST = 0x6100;
    private static final String COARSE = Manifest.permission.ACCESS_COARSE_LOCATION;
    private static final String FINE = Manifest.permission.ACCESS_FINE_LOCATION;
    private final Shell shell;
    private final HashMap<Integer, Stream> streams = new HashMap<>();
    private boolean visible, asking;

    Locations(Shell shell) { this.shell = shell; }

    void update(int id, boolean start, boolean precise, boolean high) {
        Stream old = streams.remove(id);
        if (old != null) old.detach();
        if (!start) return;
        Stream s = new Stream(id, precise, high);
        if (streams.size() >= 8) { s.error(2); return; }
        streams.put(id, s);
        pump();
    }

    void foreground(boolean on) {
        visible = on;
        if (on) pump();
        else for (Stream s : streams.values()) s.detach();
    }

    void activityDestroyed() {
        asking = false;
        for (Stream s : new ArrayList<>(streams.values())) s.error(2);
    }

    void clear() {
        for (Stream s : streams.values()) s.detach();
        streams.clear();
    }

    void permissionResult() {
        asking = false;
        for (Stream s : new ArrayList<>(streams.values())) {
            if (!granted(COARSE)) s.error(1);
        }
        pump();
    }

    private boolean granted(String permission) {
        return shell.act != null && shell.act.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED;
    }

    private void pump() {
        if (!visible || asking || shell.act == null) return;
        for (Stream s : new ArrayList<>(streams.values())) {
            if (s.manager != null) continue;
            try {
                if (!s.asked && !granted(s.precise ? FINE : COARSE)) {
                    s.asked = asking = true;
                    shell.act.requestPermissions(s.precise ? new String[]{COARSE, FINE} : new String[]{COARSE}, REQUEST);
                    return;
                }
                if (!granted(COARSE)) { s.error(1); continue; }
                s.attach();
            } catch (RuntimeException e) {
                asking = false;
                s.error(e instanceof SecurityException ? 1 : 2);
            }
        }
    }

    private final class Stream implements LocationListener {
        final int id;
        final boolean precise, high;
        boolean asked;
        LocationManager manager;

        Stream(int id, boolean precise, boolean high) {
            this.id = id;
            this.precise = precise;
            this.high = precise && high;
        }

        boolean listen(String provider) {
            if (!manager.isProviderEnabled(provider)) return false;
            manager.requestLocationUpdates(provider, high ? 1000 : 5000, 0, this);
            return true;
        }

        void attach() {
            manager = (LocationManager) shell.act.getSystemService(Context.LOCATION_SERVICE);
            if (Build.VERSION.SDK_INT >= 31 && listen(LocationManager.FUSED_PROVIDER)) return;
            boolean found = listen(LocationManager.NETWORK_PROVIDER);
            if (precise && granted(FINE)) found |= listen(LocationManager.GPS_PROVIDER);
            if (!found) error(2);
        }

        void detach() {
            if (manager == null) return;
            try { manager.removeUpdates(this); } catch (RuntimeException ignored) {}
            manager = null;
        }

        void error(int code) {
            detach();
            streams.remove(id);
            shell.send(27, new Wire.Enc().u32(1).u32(id).u32(code).done());
        }

        @Override public void onLocationChanged(Location l) {
            if (!visible || manager == null || !l.hasAccuracy()) return;
            ByteBuffer b = ByteBuffer.allocate(72);
            b.putInt(1).putInt(id).putLong(l.getTime());
            b.putDouble(l.getLatitude()).putDouble(l.getLongitude()).putDouble(l.getAccuracy());
            b.putDouble(l.hasAltitude() ? l.getAltitude() : Double.NaN);
            b.putDouble(l.hasVerticalAccuracy() ? l.getVerticalAccuracyMeters() : Double.NaN);
            b.putDouble(l.hasBearing() ? l.getBearing() : Double.NaN);
            b.putDouble(l.hasSpeed() ? l.getSpeed() : Double.NaN);
            shell.send(26, b.array());
        }

        @Override public void onProviderDisabled(String provider) {
            if (manager != null && !manager.isLocationEnabled()) error(2);
        }
        @Override public void onProviderEnabled(String provider) {}
        @Override public void onStatusChanged(String provider, int status, Bundle extras) {}
    }
}
