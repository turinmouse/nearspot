package com.nearspot;

import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothManager;
import android.bluetooth.le.*;
import android.content.Context;
import android.content.ContextWrapper;
import android.net.ConnectivityManager;
import android.os.Handler;
import android.os.Looper;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Proxy;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;

public final class Bridge {
    private static void fail(int code, Object message) {
        System.err.println("ERR\t" + message);
        System.exit(code);
    }

    private static void error(Throwable e) {
        while (e instanceof InvocationTargetException && e.getCause() != null) e = e.getCause();
        fail(e instanceof SecurityException ? 3 : 1, e);
    }

    private static void initMainline(Class<?> thread) {
        try {
            thread.getDeclaredMethod("initializeMainlineModules").invoke(null);
        } catch (Throwable ignored) {}
        try {
            Class<?> init = Class.forName("android.bluetooth.BluetoothFrameworkInitializer");
            Object existing = init.getMethod("getBluetoothServiceManager").invoke(null);
            if (existing == null) {
                Class<?> mgr = Class.forName("android.os.BluetoothServiceManager");
                java.lang.reflect.Constructor<?> ctor = mgr.getDeclaredConstructor();
                ctor.setAccessible(true);
                init.getMethod("setBluetoothServiceManager", mgr).invoke(null, ctor.newInstance());
            }
        } catch (Throwable ignored) {}
    }

    private static Context context(String pkg) throws Exception {
        try {
            Class<?> vm = Class.forName("dalvik.system.VMRuntime");
            Object runtime = vm.getDeclaredMethod("getRuntime").invoke(null);
            vm.getDeclaredMethod("setHiddenApiExemptions", String[].class)
                .invoke(runtime, (Object) new String[]{"L"});
        } catch (ReflectiveOperationException ignored) {}
        Class<?> thread = Class.forName("android.app.ActivityThread");
        initMainline(thread);
        Object instance = thread.getMethod("systemMain").invoke(null);
        Context base = (Context)thread.getMethod("getSystemContext").invoke(instance);
        if (pkg.isEmpty() || pkg.equals("android")) return base;
        Context attributed = base.createPackageContext(pkg, 0);
        return new ContextWrapper(attributed) {
            public String getPackageName() { return pkg; }
            public String getOpPackageName() { return pkg; }
        };
    }

    private static boolean isBleAvailable(BluetoothAdapter adapter) throws Exception {
        if (adapter.isEnabled()) return true;
        try {
            Object enabled = adapter.getClass().getMethod("isLeEnabled").invoke(adapter);
            return Boolean.TRUE.equals(enabled);
        } catch (NoSuchMethodException ignored) {
            return false;
        }
    }

    private static void scan(Context ctx, long duration, int mode) throws Exception {
        if (duration <= 0) fail(2, "duration must be positive");
        if (mode < 0 || mode > 2) fail(2, "invalid scan mode");
        BluetoothManager bm = (BluetoothManager)ctx.getSystemService("bluetooth");
        if (bm == null) fail(4, "Bluetooth service unavailable");
        BluetoothAdapter adapter = bm.getAdapter();
        if (adapter == null || !isBleAvailable(adapter)) fail(4, "Bluetooth disabled");
        BluetoothLeScanner scanner = adapter.getBluetoothLeScanner();
        if (scanner == null) fail(4, "scanner unavailable");
        ScanFilter filter = new ScanFilter.Builder().setManufacturerData(0x004c, new byte[0]).build();
        ScanSettings.Builder settings = new ScanSettings.Builder().setScanMode(mode).setCallbackType(1);
        optionalBoolean(settings, "setLegacy", false);
        AtomicInteger count = new AtomicInteger();
        ScanCallback cb = new ScanCallback() {
            public void onScanResult(int type, ScanResult r) {
                try {
                    if (r.getDevice() == null || r.getScanRecord() == null) return;
                    byte[] data = r.getScanRecord().getManufacturerSpecificData(0x004c);
                    if (data == null || data.length == 0) return;
                    StringBuilder hex = new StringBuilder();
                    for (byte b : data) hex.append(String.format("%02X", b));
                    System.out.println("ADV\t" + r.getDevice().getAddress() + "\t" + r.getRssi() + "\t" + hex);
                    System.out.flush();
                    count.incrementAndGet();
                } catch (RuntimeException e) { error(e); }
            }
            public void onBatchScanResults(List<ScanResult> results) {
                for (ScanResult r : results) onScanResult(1, r);
            }
            public void onScanFailed(int code) { fail(1, "scan failed " + code); }
        };
        scanner.startScan(Collections.singletonList(filter), settings.build(), cb);
        AtomicBoolean stopped = new AtomicBoolean();
        Runnable finish = () -> {
            if (!stopped.compareAndSet(false, true)) return;
            try {
                scanner.stopScan(cb);
                System.out.println("DONE\t" + count.get());
                System.out.flush();
                System.exit(0);
            } catch (RuntimeException e) { error(e); }
        };
        Handler main = new Handler(Looper.getMainLooper());
        main.postDelayed(finish, duration);
        Thread stopper = new Thread(() -> {
            try {
                if (System.in.read() != -1) main.postDelayed(finish, 0);
            } catch (Throwable ignored) {}
        });
        stopper.setDaemon(true);
        stopper.start();
    }

    private static void optionalBoolean(Object obj, String name, boolean value) throws Exception {
        try { obj.getClass().getMethod(name, boolean.class).invoke(obj, value); }
        catch (NoSuchMethodException ignored) {}
    }

    private static void tether(Context ctx, boolean start, long timeout) throws Exception {
        Object manager = ctx.getSystemService("tethering");
        CountDownLatch done = new CountDownLatch(1);
        AtomicInteger result = new AtomicInteger(-1);
        String strategy;
        if (manager != null) {
            strategy = "TetheringManager";
            Class<?> tm = Class.forName("android.net.TetheringManager");
            if (start) {
                Class<?> request = Class.forName(tm.getName() + "$TetheringRequest");
                Object builder = Class.forName(request.getName() + "$Builder").getConstructor(int.class).newInstance(0);
                optionalBoolean(builder, "setShouldShowEntitlementUi", false);
                optionalBoolean(builder, "setExemptFromEntitlementCheck", true);
                Object req = builder.getClass().getMethod("build").invoke(builder);
                Class<?> callback = Class.forName(tm.getName() + "$StartTetheringCallback");
                Object cb = Proxy.newProxyInstance(Bridge.class.getClassLoader(), new Class<?>[]{callback}, (proxy, method, args) -> {
                    switch (method.getName()) {
                        case "onTetheringStarted": result.set(0); done.countDown(); break;
                        case "onTetheringFailed": result.set((Integer)args[0]); done.countDown(); break;
                        case "hashCode": return System.identityHashCode(proxy);
                        case "equals": return proxy == args[0];
                        case "toString": return "NearSpot tethering callback";
                    }
                    return null;
                });
                tm.getMethod("startTethering", request, Executor.class, callback)
                    .invoke(manager, req, (Executor)Runnable::run, cb);
            } else tm.getMethod("stopTethering", int.class).invoke(manager, 0);
        } else {
            strategy = "ConnectivityManager";
            ConnectivityManager cm = (ConnectivityManager)ctx.getSystemService("connectivity");
            if (start) cm.startTethering(0, false, new ConnectivityManager.OnStartTetheringCallback() {
                public void onTetheringStarted() { result.set(0); done.countDown(); }
                public void onTetheringFailed() { done.countDown(); }
            });
            else cm.stopTethering(0);
        }
        if (start && (!done.await(timeout, TimeUnit.MILLISECONDS) || result.get() != 0))
            fail(1, "tethering failed or timed out: " + result.get());
        System.out.println("OK\t" + strategy);
        System.out.flush();
        System.exit(0);
    }

    public static void main(String[] args) {
        try {
            if (args.length == 0) fail(2, "missing command");
            Looper.prepareMainLooper();
            if (args[0].equals("scan") && (args.length == 3 || args.length == 4)) {
                int mode = args.length == 4 ? Integer.parseInt(args[3]) : 2;
                scan(context(args[2]), Long.parseLong(args[1]), mode);
            } else if ((args[0].equals("tether-start") || args[0].equals("tether-stop")) && args.length <= 2) {
                Context ctx = context("");
                long timeout = args.length == 2 ? Long.parseLong(args[1]) : 10000;
                new Thread(() -> {
                    try { tether(ctx, args[0].equals("tether-start"), timeout); }
                    catch (Throwable e) { error(e); }
                }).start();
            } else fail(2, "invalid arguments");
            Looper.loop();
        } catch (NumberFormatException e) { fail(2, e); }
        catch (Throwable e) { error(e); }
    }
}
