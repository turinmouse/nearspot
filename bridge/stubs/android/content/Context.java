package android.content;
public abstract class Context { public abstract Object getSystemService(String name); public abstract Context createPackageContext(String name,int flags) throws Exception; public abstract String getPackageName(); public abstract String getOpPackageName(); }
