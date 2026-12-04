package ai.prophey.agentteams;

import android.graphics.Rect;
import android.webkit.WebView;
import androidx.core.content.ContextCompat;
import androidx.core.util.Consumer;
import androidx.window.java.layout.WindowInfoTrackerCallbackAdapter;
import androidx.window.layout.DisplayFeature;
import androidx.window.layout.FoldingFeature;
import androidx.window.layout.WindowInfoTracker;
import androidx.window.layout.WindowLayoutInfo;
import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import org.json.JSONObject;

/**
 * What the WebView cannot tell the page (mobile/host.js turns it into --fs and viewport segments):
 * the system font scale, and the fold from Jetpack WindowManager in CSS px of the WebView.
 */
@CapacitorPlugin(name = "AgentTeamsDisplay")
public class DisplayPlugin extends Plugin {

    private WindowInfoTrackerCallbackAdapter tracker;
    private JSObject fold;
    private final Consumer<WindowLayoutInfo> onLayout = (info) -> {
        fold = foldOf(info);
        notifyListeners("change", state(), true);
    };

    @Override
    public void load() {
        // The page scales its text through --fs; the WebView must not scale it a second time.
        getBridge().getWebView().getSettings().setTextZoom(100);
        tracker = new WindowInfoTrackerCallbackAdapter(WindowInfoTracker.getOrCreate(getContext()));
    }

    @Override
    protected void handleOnStart() {
        tracker.addWindowLayoutInfoListener(getActivity(), ContextCompat.getMainExecutor(getContext()), onLayout);
    }

    @Override
    protected void handleOnStop() {
        tracker.removeWindowLayoutInfoListener(onLayout);
    }

    @PluginMethod
    public void get(PluginCall call) {
        call.resolve(state());
    }

    private JSObject state() {
        JSObject s = new JSObject();
        s.put("fontScale", getContext().getResources().getConfiguration().fontScale);
        s.put("fold", fold == null ? JSONObject.NULL : fold);
        return s;
    }

    private JSObject foldOf(WindowLayoutInfo info) {
        for (DisplayFeature feature : info.getDisplayFeatures()) {
            if (feature instanceof FoldingFeature) return toCss((FoldingFeature) feature);
        }
        return null;
    }

    private JSObject toCss(FoldingFeature f) {
        WebView web = getBridge().getWebView();
        int[] at = new int[2];
        web.getLocationInWindow(at);
        float d = getContext().getResources().getDisplayMetrics().density;
        Rect b = f.getBounds();
        JSObject o = new JSObject();
        o.put("left", Math.round((b.left - at[0]) / d));
        o.put("top", Math.round((b.top - at[1]) / d));
        o.put("right", Math.round((b.right - at[0]) / d));
        o.put("bottom", Math.round((b.bottom - at[1]) / d));
        o.put("vertical", f.getOrientation() == FoldingFeature.Orientation.VERTICAL);
        o.put("separating", f.isSeparating());
        o.put("halfOpened", f.getState() == FoldingFeature.State.HALF_OPENED);
        return o;
    }
}
