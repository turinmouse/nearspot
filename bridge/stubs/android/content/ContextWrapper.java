package android.content;
public class ContextWrapper extends Context { public ContextWrapper(Context base) {} public Object getSystemService(String name){return null;} public Context createPackageContext(String name,int flags){return null;} public String getPackageName(){return null;} public String getOpPackageName(){return null;} }
