package ai.prophey.agentteams;

import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.net.Uri;
import android.os.Build;
import android.provider.Settings;
import androidx.activity.result.ActivityResult;
import androidx.core.content.FileProvider;
import androidx.core.content.pm.PackageInfoCompat;
import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.ActivityCallback;
import com.getcapacitor.annotation.CapacitorPlugin;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.HashSet;
import java.util.Locale;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

/**
 * In-app updates for the Android build, which ships only as a signed APK on GitHub Releases (mobile/README.md):
 * check() reads latest-android.json and compares its versionCode with the installed one, download() fetches the APK
 * into cache/updates (progress as "status" events), checks its size, sha256, package name, versionCode and signing
 * certificate against the installed app, and install() hands it to the system installer through the FileProvider,
 * first sending the user to 安装未知应用 when the app may not install packages yet. The release being downloaded is
 * kept next to the APK (release.json), so a verified download survives the process being killed. mobile/host.js wraps it.
 */
@CapacitorPlugin(name = "AgentTeamsUpdate")
public class UpdatePlugin extends Plugin {

    private static final String MANIFEST_URL = "https://github.com/touwaeriol/agent-teams/releases/latest/download/latest-android.json";
    private static final String APK_URL = "https://github.com/touwaeriol/agent-teams/releases/download/v%s/%s";
    private static final String APK_TYPE = "application/vnd.android.package-archive";
    private static final String RELEASE_FILE = "release.json";
    private static final String PARTIAL = ".part";
    private static final int MANIFEST_MAX_BYTES = 64 * 1024;
    private static final long PROGRESS_EVERY_MS = 250;

    /** One release as latest-android.json describes it. */
    private static final class Release {

        final String json;
        final String version;
        final long versionCode;
        final String file;
        final String sha256;
        final long size;

        Release(String text) throws Exception {
            JSONObject j = new JSONObject(text);
            json = text;
            version = j.optString("version");
            versionCode = j.optLong("versionCode");
            file = j.optString("file");
            sha256 = j.optString("sha256").toLowerCase(Locale.ROOT);
            size = j.optLong("size");
            // Only these shapes may go into the download URL and the cache path.
            if (!version.matches("\\d+\\.\\d+\\.\\d+") || !file.matches("[\\w.-]+\\.apk") || !sha256.matches("[0-9a-f]{64}") || versionCode <= 0 || size <= 0) {
                throw new IOException("invalid latest-android.json");
            }
        }
    }

    // Checks run apart from the download, so 检查更新 answers while an APK is coming in.
    private final ExecutorService checker = Executors.newSingleThreadExecutor();
    // One download (or restore of a finished one) at a time.
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private volatile Release latest;
    private volatile File ready;
    private volatile JSObject status = state("idle", null);

    @Override
    public void load() {
        worker.execute(this::prune);
    }

    @PluginMethod
    public void check(PluginCall call) {
        checker.execute(() -> {
            try {
                Release r = new Release(new String(fetch(MANIFEST_URL, MANIFEST_MAX_BYTES), StandardCharsets.UTF_8));
                latest = r;
                JSObject res = new JSObject();
                res.put("version", r.version);
                res.put("versionCode", r.versionCode);
                res.put("current", current());
                res.put("available", r.versionCode > installedVersionCode());
                call.resolve(res);
            } catch (Exception e) {
                call.reject(message(e));
            }
        });
    }

    /** Starts downloading the release the last check() found; progress and the outcome come as "status" events. */
    @PluginMethod
    public void download(PluginCall call) {
        Release r = latest;
        if (r == null) {
            call.reject("check() first");
            return;
        }
        call.resolve();
        // The single worker runs one download at a time; a second request for the same release only repeats the outcome.
        worker.execute(() -> fetchRelease(r));
    }

    /** The current status; after a restart a verified APK left in the cache counts as downloaded again. */
    @PluginMethod
    public void status(PluginCall call) {
        if (ready != null || "downloading".equals(status.getString("state"))) {
            call.resolve(status);
            return;
        }
        worker.execute(() -> {
            restore();
            call.resolve(status);
        });
    }

    @PluginMethod
    public void install(PluginCall call) {
        worker.execute(() -> {
            if (ready == null) restore();
            if (ready == null || !ready.isFile()) {
                call.reject("no verified update downloaded");
                return;
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !getContext().getPackageManager().canRequestPackageInstalls()) {
                Intent ask = new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + getContext().getPackageName()));
                getBridge().executeOnMainThread(() -> startActivityForResult(call, ask, "afterInstallPermission"));
                return;
            }
            launchInstaller(call);
        });
    }

    /** Back from 安装未知应用: install when allowed, otherwise leave the download for the next 立即安装. */
    @ActivityCallback
    private void afterInstallPermission(PluginCall call, ActivityResult result) {
        if (call == null) return;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !getContext().getPackageManager().canRequestPackageInstalls()) {
            JSObject res = new JSObject();
            res.put("installing", false);
            res.put("reason", "permission");
            call.resolve(res);
            return;
        }
        launchInstaller(call);
    }

    private void launchInstaller(PluginCall call) {
        Context ctx = getContext();
        Uri uri = FileProvider.getUriForFile(ctx, ctx.getPackageName() + ".fileprovider", ready);
        Intent intent = new Intent(Intent.ACTION_VIEW).setDataAndType(uri, APK_TYPE);
        intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_ACTIVITY_NEW_TASK);
        try {
            getActivity().startActivity(intent);
        } catch (Exception e) {
            call.reject(message(e));
            return;
        }
        JSObject res = new JSObject();
        res.put("installing", true);
        call.resolve(res);
    }

    private File dir() {
        return new File(getContext().getCacheDir(), "updates");
    }

    private void fetchRelease(Release r) {
        File apk = new File(dir(), r.file);
        if (apk.equals(ready) && apk.isFile()) {
            publish(state("downloaded", r.version));
            return;
        }
        File part = new File(dir(), r.file + PARTIAL);
        try {
            clear();
            write(new File(dir(), RELEASE_FILE), r.json.getBytes(StandardCharsets.UTF_8));
            download(r, part);
            verify(r, part);
            if (!part.renameTo(apk)) throw new IOException("cannot move " + part);
            ready = apk;
            publish(state("downloaded", r.version));
        } catch (Exception e) {
            part.delete();
            JSObject failed = state("failed", r.version);
            failed.put("message", message(e));
            publish(failed);
        }
    }

    private void download(Release r, File part) throws Exception {
        MessageDigest sha = MessageDigest.getInstance("SHA-256");
        HttpURLConnection conn = open(String.format(APK_URL, r.version, r.file));
        long done = 0;
        long shown = 0;
        try (InputStream in = conn.getInputStream(); OutputStream out = new FileOutputStream(part)) {
            byte[] buf = new byte[64 * 1024];
            for (int n; (n = in.read(buf)) > 0; ) {
                done += n;
                if (done > r.size) throw new IOException("larger than " + r.size + " bytes");
                sha.update(buf, 0, n);
                out.write(buf, 0, n);
                long now = System.currentTimeMillis();
                if (now - shown < PROGRESS_EVERY_MS) continue;
                shown = now;
                publish(progress(r, done));
            }
        } finally {
            conn.disconnect();
        }
        publish(progress(r, done));
        if (done != r.size) throw new IOException("size " + done + " ≠ " + r.size);
        if (!r.sha256.equals(hex(sha.digest()))) throw new IOException("sha256 mismatch");
    }

    /** After a restart: the APK release.json names, if it is still there, newer than the app and verifies again. */
    private void restore() {
        if (ready != null) return;
        try {
            Release r = new Release(new String(read(new File(dir(), RELEASE_FILE), MANIFEST_MAX_BYTES), StandardCharsets.UTF_8));
            File apk = new File(dir(), r.file);
            if (!apk.isFile() || r.versionCode <= installedVersionCode()) return;
            if (apk.length() != r.size || !r.sha256.equals(sha256(apk))) throw new IOException("sha256 mismatch");
            verify(r, apk);
            ready = apk;
            publish(state("downloaded", r.version));
        } catch (Exception e) {
            // Nothing usable in the cache: the next 检查更新 downloads again.
        }
    }

    /** At start: drop half-finished downloads, and everything once the cached release is not newer than the app. */
    private void prune() {
        File[] files = dir().listFiles();
        if (files == null) return;
        long cached = 0;
        try {
            cached = new Release(new String(read(new File(dir(), RELEASE_FILE), MANIFEST_MAX_BYTES), StandardCharsets.UTF_8)).versionCode;
        } catch (Exception e) {
            // No (valid) release.json: nothing here can be installed.
        }
        boolean stale;
        try {
            stale = cached <= installedVersionCode();
        } catch (PackageManager.NameNotFoundException e) {
            stale = true;
        }
        for (File f : files) {
            if (stale || f.getName().endsWith(PARTIAL)) f.delete();
        }
    }

    /** The APK must be this app, the announced version, and signed with the same certificate as the installed app. */
    private void verify(Release r, File apk) throws Exception {
        PackageManager pm = getContext().getPackageManager();
        PackageInfo archive = pm.getPackageArchiveInfo(apk.getPath(), SIGNATURE_FLAGS);
        if (archive == null) throw new IOException("not a valid APK");
        if (!getContext().getPackageName().equals(archive.packageName)) throw new IOException("package " + archive.packageName);
        if (PackageInfoCompat.getLongVersionCode(archive) != r.versionCode) throw new IOException("versionCode " + PackageInfoCompat.getLongVersionCode(archive));
        Set<String> theirs = signers(archive);
        if (theirs.isEmpty() || !theirs.equals(signers(installed(SIGNATURE_FLAGS)))) throw new IOException("signing certificate differs from the installed app");
    }

    // Both: Android 9 leaves signingInfo null for some archives, signatures is the fallback (signers()).
    @SuppressWarnings("deprecation")
    private static final int SIGNATURE_FLAGS = Build.VERSION.SDK_INT >= Build.VERSION_CODES.P
        ? PackageManager.GET_SIGNING_CERTIFICATES | PackageManager.GET_SIGNATURES
        : PackageManager.GET_SIGNATURES;

    @SuppressWarnings("deprecation")
    private static Set<String> signers(PackageInfo info) throws Exception {
        Signature[] sigs = Build.VERSION.SDK_INT >= Build.VERSION_CODES.P && info.signingInfo != null ? info.signingInfo.getApkContentsSigners() : info.signatures;
        Set<String> out = new HashSet<>();
        if (sigs == null) return out;
        for (Signature s : sigs) out.add(hex(MessageDigest.getInstance("SHA-256").digest(s.toByteArray())));
        return out;
    }

    private PackageInfo installed(int flags) throws PackageManager.NameNotFoundException {
        return getContext().getPackageManager().getPackageInfo(getContext().getPackageName(), flags);
    }

    private long installedVersionCode() throws PackageManager.NameNotFoundException {
        return PackageInfoCompat.getLongVersionCode(installed(0));
    }

    private JSObject current() throws PackageManager.NameNotFoundException {
        PackageInfo info = installed(0);
        JSObject o = new JSObject();
        o.put("version", info.versionName);
        o.put("versionCode", PackageInfoCompat.getLongVersionCode(info));
        return o;
    }

    private void publish(JSObject s) {
        status = s;
        notifyListeners("status", s);
    }

    private static JSObject state(String state, String version) {
        JSObject s = new JSObject();
        s.put("state", state);
        if (version != null) s.put("version", version);
        return s;
    }

    private static JSObject progress(Release r, long done) {
        JSObject s = state("downloading", r.version);
        s.put("done", done);
        s.put("total", r.size);
        return s;
    }

    private static HttpURLConnection open(String url) throws IOException {
        HttpURLConnection conn = (HttpURLConnection) new URL(url).openConnection();
        conn.setConnectTimeout(15000);
        conn.setReadTimeout(30000);
        conn.setInstanceFollowRedirects(true);
        if (conn.getResponseCode() != HttpURLConnection.HTTP_OK) {
            int code = conn.getResponseCode();
            conn.disconnect();
            throw new IOException("HTTP " + code);
        }
        return conn;
    }

    private static byte[] fetch(String url, int max) throws IOException {
        HttpURLConnection conn = open(url);
        try (InputStream in = conn.getInputStream()) {
            return readAll(in, max);
        } finally {
            conn.disconnect();
        }
    }

    private static byte[] read(File f, int max) throws IOException {
        try (InputStream in = new FileInputStream(f)) {
            return readAll(in, max);
        }
    }

    /** At most `max` bytes, else an error (a manifest is a few hundred bytes). */
    private static byte[] readAll(InputStream in, int max) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[8192];
        for (int n; (n = in.read(buf)) > 0; ) {
            if (out.size() + n > max) throw new IOException("larger than " + max + " bytes");
            out.write(buf, 0, n);
        }
        return out.toByteArray();
    }

    private static void write(File f, byte[] bytes) throws IOException {
        try (OutputStream out = new FileOutputStream(f)) {
            out.write(bytes);
        }
    }

    private static String sha256(File f) throws Exception {
        MessageDigest sha = MessageDigest.getInstance("SHA-256");
        try (InputStream in = new FileInputStream(f)) {
            byte[] buf = new byte[64 * 1024];
            for (int n; (n = in.read(buf)) > 0; ) sha.update(buf, 0, n);
        }
        return hex(sha.digest());
    }

    private void clear() throws IOException {
        File d = dir();
        if (!d.isDirectory() && !d.mkdirs()) throw new IOException("cannot create " + d);
        File[] old = d.listFiles();
        if (old != null) for (File f : old) f.delete();
        ready = null;
    }

    private static String hex(byte[] bytes) {
        StringBuilder sb = new StringBuilder();
        for (byte b : bytes) sb.append(String.format("%02x", b));
        return sb.toString();
    }

    private static String message(Exception e) {
        return e.getMessage() != null ? e.getMessage() : e.getClass().getSimpleName();
    }
}
