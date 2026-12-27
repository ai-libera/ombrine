"""Exercise the location permission coordinator without an Android runtime."""
import pathlib
import subprocess
import sys

out = pathlib.Path(sys.argv[1])
out.mkdir(parents=True, exist_ok=True)
sources = {
'android/Manifest.java': '''package android; public class Manifest { public static class permission { public static final String ACCESS_COARSE_LOCATION="coarse", ACCESS_FINE_LOCATION="fine"; }}''',
'android/content/Context.java': '''package android.content; public class Context { public static final String LOCATION_SERVICE="location"; }''',
'android/content/pm/PackageManager.java': '''package android.content.pm; public class PackageManager { public static final int PERMISSION_GRANTED=0; }''',
'android/os/Build.java': '''package android.os; public class Build { public static class VERSION { public static final int SDK_INT=31; }}''',
'android/os/Bundle.java': '''package android.os; public class Bundle {}''',
'android/location/LocationListener.java': '''package android.location; public interface LocationListener { void onLocationChanged(Location l); void onProviderDisabled(String p); void onProviderEnabled(String p); void onStatusChanged(String p,int s,android.os.Bundle b); }''',
'android/location/Location.java': '''package android.location; public class Location {
 public boolean hasAccuracy(){return true;} public long getTime(){return 1;}
 public double getLatitude(){return 0;} public double getLongitude(){return 0;}
 public float getAccuracy(){return 1;} public boolean hasAltitude(){return false;}
 public double getAltitude(){return 0;} public boolean hasVerticalAccuracy(){return false;}
 public float getVerticalAccuracyMeters(){return 0;} public boolean hasBearing(){return false;}
 public float getBearing(){return 0;} public boolean hasSpeed(){return false;} public float getSpeed(){return 0;}
}''',
'android/location/LocationManager.java': '''package android.location; public class LocationManager {
 public static final String FUSED_PROVIDER="fused",NETWORK_PROVIDER="network",GPS_PROVIDER="gps";
 public boolean isProviderEnabled(String s){return true;} public boolean isLocationEnabled(){return true;}
 public void requestLocationUpdates(String p,long t,float d,LocationListener l){} public void removeUpdates(LocationListener l){}
}''',
'org/ombrine/browser/Shell.java': '''package org.ombrine.browser;
class Shell { Activity act=new Activity(); int errors;
 void send(int type,byte[] b){if(type==27)errors++;}
 static class Activity { int prompts; boolean granted;
 int checkSelfPermission(String s){return granted?0:-1;}
 void requestPermissions(String[] p,int r){prompts++;}
 Object getSystemService(String s){return new android.location.LocationManager();}
 }}''',
'org/ombrine/browser/Wire.java': '''package org.ombrine.browser; class Wire { static class Enc { Enc u32(int n){return this;} byte[] done(){return new byte[0];} }}''',
'org/ombrine/browser/LocationTest.java': '''package org.ombrine.browser;
public class LocationTest {
 public static void main(String[] args) {
  Shell shell=new Shell(); Locations locations=new Locations(shell);
  locations.foreground(true); locations.update(1,true,false,false);
  if(shell.act.prompts!=1)throw new AssertionError("initial prompt");
  locations.activityDestroyed();
  shell.act=new Shell.Activity(); locations.foreground(true); locations.update(2,true,false,false);
  if(shell.act.prompts!=1)throw new AssertionError("asking remained stuck after destruction");
  locations.update(3,true,false,false); locations.permissionResult();
  if(shell.act.prompts!=1)throw new AssertionError("denial prompted queued stream again");
  if(shell.errors!=3)throw new AssertionError("pending streams not settled");
  System.out.println("location recreation and concurrent denial passed");
 }
}''',
}
paths=[]
for name,source in sources.items():
 p=out/name
 p.parent.mkdir(parents=True,exist_ok=True)
 p.write_text(source)
 paths.append(str(p))
source=pathlib.Path(__file__).resolve().parents[2]/'src/org/ombrine/browser/Locations.java'
subprocess.run(['javac','--release','8','-d',str(out),*paths,str(source)],check=True)
subprocess.run(['java','-cp',str(out),'org.ombrine.browser.LocationTest'],check=True)
