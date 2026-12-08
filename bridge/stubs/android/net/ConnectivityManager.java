package android.net;
public class ConnectivityManager { public static abstract class OnStartTetheringCallback { public void onTetheringStarted(){} public void onTetheringFailed(){} } public void startTethering(int type,boolean show,OnStartTetheringCallback cb){} public void stopTethering(int type){} }
