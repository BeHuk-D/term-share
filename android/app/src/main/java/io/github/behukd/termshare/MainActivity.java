package io.github.behukd.termshare;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.net.Uri;
import android.net.http.SslError;
import android.os.Build;
import android.os.Bundle;
import android.view.LayoutInflater;
import android.view.View;
import android.view.WindowManager;
import android.webkit.CookieManager;
import android.webkit.JavascriptInterface;
import android.webkit.JsResult;
import android.webkit.SslErrorHandler;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ProgressBar;
import android.widget.TextView;

import org.json.JSONObject;

import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Locale;
import java.util.Map;

public class MainActivity extends Activity {
    private static final String PREFS = "term-share";
    private static final String KEY_URL = "server_url";
    private static final String KEY_TOKEN = "token";
    private static final String KEY_KEEP_ON = "keep_screen_on";
    private static final String BRIDGE = "TermShareAndroid";
    private static final String CHANNEL_ID = "term-share";
    private static final int REQ_FILE = 1001;
    private static final int REQ_NOTIFY = 1002;

    private SharedPreferences prefs;
    private WebView web;
    private View setupView;
    private View errorView;
    private ProgressBar progress;
    private TextView setupError;
    private EditText urlInput;
    private EditText tokenInput;
    private TextView errorText;
    private ValueCallback<Uri[]> fileCallback;

    private String baseUrl = "";
    private boolean pageError;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        setContentView(R.layout.activity_main);

        prefs = getSharedPreferences(PREFS, MODE_PRIVATE);
        web = findViewById(R.id.web);
        setupView = findViewById(R.id.setup);
        errorView = findViewById(R.id.error);
        progress = findViewById(R.id.progress);
        setupError = findViewById(R.id.setup_error);
        urlInput = findViewById(R.id.setup_url);
        tokenInput = findViewById(R.id.setup_token);
        errorText = findViewById(R.id.error_text);

        configureWebView();
        createNotificationChannel();
        bindSetup();
        bindError();

        baseUrl = prefs.getString(KEY_URL, "");
        if (baseUrl.isEmpty()) {
            showSetup(null);
        } else {
            urlInput.setText(baseUrl);
            tokenInput.setText(prefs.getString(KEY_TOKEN, ""));
            startSession(prefs.getString(KEY_TOKEN, ""));
        }
    }

    private void configureWebView() {
        if ((getApplicationInfo().flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0) {
            WebView.setWebContentsDebuggingEnabled(true);
        }

        WebSettings settings = web.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setSaveFormData(false);
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        settings.setSupportZoom(false);
        settings.setBuiltInZoomControls(false);
        settings.setDisplayZoomControls(false);
        settings.setMediaPlaybackRequiresUserGesture(true);
        settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        settings.setCacheMode(WebSettings.LOAD_DEFAULT);
        settings.setUserAgentString(settings.getUserAgentString() + " term-share-android/1.0");

        web.setBackgroundColor(Color.rgb(0x11, 0x11, 0x1b));
        CookieManager cookies = CookieManager.getInstance();
        cookies.setAcceptCookie(true);
        cookies.setAcceptThirdPartyCookies(web, false);

        web.setWebViewClient(new Client());
        web.setWebChromeClient(new Chrome());
        web.addJavascriptInterface(new Bridge(), BRIDGE);
    }

    private void bindSetup() {
        findViewById(R.id.setup_paste).setOnClickListener(v -> {
            ClipboardManager clipboard = (ClipboardManager) getSystemService(Context.CLIPBOARD_SERVICE);
            if (clipboard == null) return;
            ClipData clip = clipboard.getPrimaryClip();
            if (clip == null || clip.getItemCount() == 0) return;
            CharSequence text = clip.getItemAt(0).coerceToText(this);
            if (text != null) tokenInput.setText(text.toString().trim());
        });

        findViewById(R.id.setup_connect).setOnClickListener(v -> {
            String url = normalizeUrl(urlInput.getText().toString());
            if (url == null) {
                setupError.setText(R.string.error_bad_url);
                return;
            }
            String token = tokenInput.getText().toString().trim();
            prefs.edit().putString(KEY_URL, url).putString(KEY_TOKEN, token).apply();
            baseUrl = url;
            startSession(token);
        });
    }

    private void bindError() {
        findViewById(R.id.error_retry).setOnClickListener(v -> {
            errorView.setVisibility(View.GONE);
            startSession(prefs.getString(KEY_TOKEN, ""));
        });
        findViewById(R.id.error_settings).setOnClickListener(v -> showSettings());
    }

    private void startSession(String token) {
        if (baseUrl.isEmpty()) {
            showSetup(null);
            return;
        }
        setupView.setVisibility(View.GONE);
        errorView.setVisibility(View.GONE);
        web.setVisibility(View.VISIBLE);
        progress.setVisibility(View.VISIBLE);
        applyKeepScreenOn();
        if (token == null || token.isEmpty()) {
            load(baseUrl);
            return;
        }
        loginAndLoad(token);
    }

    private void loginAndLoad(String token) {
        final String url = baseUrl;
        new Thread(() -> {
            int status = -1;
            String cookie = null;
            try {
                HttpURLConnection connection = (HttpURLConnection) new URL(url + "/api/login").openConnection();
                connection.setRequestMethod("POST");
                connection.setConnectTimeout(10000);
                connection.setReadTimeout(10000);
                connection.setDoOutput(true);
                connection.setInstanceFollowRedirects(false);
                connection.setRequestProperty("Content-Type", "application/json");
                byte[] body = new JSONObject().put("token", token).toString().getBytes(StandardCharsets.UTF_8);
                connection.setFixedLengthStreamingMode(body.length);
                try (OutputStream out = connection.getOutputStream()) {
                    out.write(body);
                }
                status = connection.getResponseCode();
                for (Map.Entry<String, List<String>> entry : connection.getHeaderFields().entrySet()) {
                    String name = entry.getKey();
                    if (name == null || !name.equalsIgnoreCase("Set-Cookie")) continue;
                    for (String value : entry.getValue()) {
                        if (value.startsWith("ts_session=")) {
                            cookie = value;
                            break;
                        }
                    }
                    if (cookie != null) break;
                }
                connection.disconnect();
            } catch (Exception ignored) {
            }

            final int resultStatus = status;
            final String resultCookie = cookie;
            runOnUiThread(() -> {
                if (isFinishing() || isDestroyed()) return;
                if (resultCookie != null) {
                    CookieManager.getInstance().setCookie(url, resultCookie);
                    CookieManager.getInstance().flush();
                }
                if (resultStatus == 401) {
                    prefs.edit().remove(KEY_TOKEN).apply();
                    showSetup(getString(R.string.error_invalid_token));
                    return;
                }
                if (resultStatus == 429) {
                    showSetup(getString(R.string.error_rate_limited));
                    return;
                }
                load(url);
            });
        }).start();
    }

    private void load(String url) {
        errorView.setVisibility(View.GONE);
        progress.setVisibility(View.VISIBLE);
        pageError = false;
        web.loadUrl(url.endsWith("/") ? url : url + "/");
    }

    private void showSetup(String error) {
        setupView.setVisibility(View.VISIBLE);
        web.setVisibility(View.GONE);
        errorView.setVisibility(View.GONE);
        progress.setVisibility(View.GONE);
        setupError.setText(error == null ? "" : error);
        urlInput.setText(baseUrl);
        tokenInput.setText(prefs.getString(KEY_TOKEN, ""));
    }

    private void showSettings() {
        View content = LayoutInflater.from(this).inflate(R.layout.dialog_settings, null);
        EditText url = content.findViewById(R.id.settings_url);
        EditText token = content.findViewById(R.id.settings_token);
        CheckBox keepOn = content.findViewById(R.id.settings_keep_on);
        TextView error = content.findViewById(R.id.settings_error);
        url.setText(baseUrl);
        token.setText(prefs.getString(KEY_TOKEN, ""));
        keepOn.setChecked(prefs.getBoolean(KEY_KEEP_ON, false));

        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.settings_title)
                .setView(content)
                .setPositiveButton(R.string.save, null)
                .setNeutralButton(R.string.reload, null)
                .setNegativeButton(android.R.string.cancel, null)
                .create();

        dialog.setOnShowListener(shown -> {
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
                String normalized = normalizeUrl(url.getText().toString());
                if (normalized == null) {
                    error.setText(R.string.error_bad_url);
                    return;
                }
                String value = token.getText().toString().trim();
                prefs.edit()
                        .putString(KEY_URL, normalized)
                        .putString(KEY_TOKEN, value)
                        .putBoolean(KEY_KEEP_ON, keepOn.isChecked())
                        .apply();
                baseUrl = normalized;
                dialog.dismiss();
                startSession(value);
            });
            dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setOnClickListener(v -> {
                dialog.dismiss();
                if (baseUrl.isEmpty()) {
                    showSetup(null);
                } else {
                    errorView.setVisibility(View.GONE);
                    web.reload();
                }
            });
            content.findViewById(R.id.settings_logout).setOnClickListener(v -> {
                dialog.dismiss();
                logoutAndClear();
            });
        });
        dialog.show();
    }

    private void logoutAndClear() {
        CookieManager cookies = CookieManager.getInstance();
        cookies.removeAllCookies(null);
        cookies.flush();
        prefs.edit().remove(KEY_TOKEN).apply();
        if (baseUrl.isEmpty()) {
            showSetup(null);
        } else {
            load(baseUrl);
        }
    }

    private void applyKeepScreenOn() {
        if (prefs.getBoolean(KEY_KEEP_ON, false)) {
            getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        } else {
            getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        }
    }

    private void createNotificationChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return;
        NotificationManager manager = getSystemService(NotificationManager.class);
        if (manager == null) return;
        NotificationChannel channel = new NotificationChannel(CHANNEL_ID, "Terminal events", NotificationManager.IMPORTANCE_HIGH);
        channel.setDescription("Command completion and permission requests");
        manager.createNotificationChannel(channel);
    }

    private boolean canNotify() {
        return Build.VERSION.SDK_INT < 33
                || checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED;
    }

    private void postNotification(String title, String body) {
        if (!canNotify()) return;
        NotificationManager manager = (NotificationManager) getSystemService(Context.NOTIFICATION_SERVICE);
        if (manager == null) return;
        String text = body == null ? "" : body;
        Intent intent = new Intent(this, MainActivity.class);
        intent.setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP);
        PendingIntent pending = PendingIntent.getActivity(this, 0, intent,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        Notification notification = new Notification.Builder(this, CHANNEL_ID)
                .setSmallIcon(android.R.drawable.ic_dialog_info)
                .setContentTitle(title == null || title.isEmpty() ? "term-share" : title)
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setAutoCancel(true)
                .setContentIntent(pending)
                .build();
        manager.notify((int) (System.currentTimeMillis() & 0x7fffffff), notification);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        if (requestCode == REQ_FILE) {
            ValueCallback<Uri[]> callback = fileCallback;
            fileCallback = null;
            if (callback == null) return;
            Uri[] result = null;
            if (resultCode == RESULT_OK && data != null) {
                if (data.getClipData() != null) {
                    ClipData clip = data.getClipData();
                    result = new Uri[clip.getItemCount()];
                    for (int i = 0; i < clip.getItemCount(); i++) {
                        result[i] = clip.getItemAt(i).getUri();
                    }
                } else if (data.getData() != null) {
                    result = new Uri[]{data.getData()};
                }
            }
            callback.onReceiveValue(result);
            return;
        }
        super.onActivityResult(requestCode, resultCode, data);
    }

    private void showError(String message) {
        progress.setVisibility(View.GONE);
        errorText.setText(message);
        errorView.setVisibility(View.VISIBLE);
    }

    private void inject() {
        String js = "(function(){"
                + "if(!window.__tsAndroidHooked){"
                + "window.__tsAndroidHooked=true;"
                + "var original=window.fetch;"
                + "if(original){window.fetch=function(input,init){"
                + "var url=(typeof input==='string')?input:(input&&input.url)||'';"
                + "var promise=original.apply(this,arguments);"
                + "try{"
                + "if(url.indexOf('/api/logout')!==-1){"
                + "promise.then(function(r){if(r&&r.ok)TermShareAndroid.forgetToken();},function(){});"
                + "}else if(url.indexOf('/api/login')!==-1&&init&&typeof init.body==='string'){"
                + "var body=JSON.parse(init.body);"
                + "if(body&&typeof body.token==='string'){"
                + "promise.then(function(r){if(r&&r.ok)TermShareAndroid.saveToken(body.token);},function(){});"
                + "}}"
                + "}catch(e){}"
                + "return promise;};}"
                + "}"
                + "if(document.getElementById('ts-android-settings'))return;"
                + "var button=document.createElement('button');"
                + "button.type='button';button.id='ts-android-settings';button.textContent='App';"
                + "button.setAttribute('aria-label','app settings');"
                + "button.addEventListener('click',function(){TermShareAndroid.openSettings();});"
                + "var bar=document.getElementById('toolbar');"
                + "if(bar){bar.appendChild(button);}"
                + "else if(document.body){"
                + "button.style.cssText='position:fixed;right:16px;bottom:16px;z-index:2147483647;min-width:44px;height:36px;padding:0 10px;border:1px solid #313244;border-radius:8px;background:#1e1e2e;color:#cdd6f4;font:13px system-ui,sans-serif;';"
                + "document.body.appendChild(button);}"
                + "})();";
        web.evaluateJavascript(js, null);
    }

    private boolean isSameServer(Uri uri) {
        if (baseUrl.isEmpty() || uri == null) return false;
        Uri base = Uri.parse(baseUrl);
        String host = uri.getHost();
        String baseHost = base.getHost();
        if (host == null || baseHost == null) return false;
        return host.equalsIgnoreCase(baseHost) && effectivePort(uri) == effectivePort(base);
    }

    private static int effectivePort(Uri uri) {
        int port = uri.getPort();
        if (port != -1) return port;
        return "https".equalsIgnoreCase(uri.getScheme()) ? 443 : 80;
    }

    private boolean isWebViewHost(Uri uri) {
        if (uri == null) return false;
        if (isSameServer(uri)) return true;
        String host = uri.getHost();
        if (host == null) return false;
        String lower = host.toLowerCase(Locale.ROOT);
        return lower.equals("cloudflareaccess.com") || lower.endsWith(".cloudflareaccess.com");
    }

    private static String normalizeUrl(String raw) {
        String value = raw.trim();
        if (value.isEmpty()) return null;
        if (!value.contains("://")) value = "https://" + value;
        Uri uri = Uri.parse(value);
        String scheme = uri.getScheme();
        if (scheme == null) return null;
        scheme = scheme.toLowerCase(Locale.ROOT);
        if (!scheme.equals("http") && !scheme.equals("https")) return null;
        String host = uri.getHost();
        if (host == null || host.isEmpty()) return null;
        if (host.contains(":") && !host.startsWith("[")) host = "[" + host + "]";
        int port = uri.getPort();
        return scheme + "://" + host + (port == -1 ? "" : ":" + port);
    }

    private class Client extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
            Uri uri = request.getUrl();
            if (uri == null) return true;
            String scheme = uri.getScheme();
            if (scheme == null) return true;
            scheme = scheme.toLowerCase(Locale.ROOT);
            if (scheme.equals("http") || scheme.equals("https")) {
                if (isWebViewHost(uri)) return false;
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW, uri));
                } catch (Exception ignored) {
                }
                return true;
            }
            return true;
        }

        @Override
        public void onPageStarted(WebView view, String url, Bitmap favicon) {
            pageError = false;
            errorView.setVisibility(View.GONE);
        }

        @Override
        public void onPageFinished(WebView view, String url) {
            progress.setVisibility(View.GONE);
            if (!pageError) errorView.setVisibility(View.GONE);
            if (isSameServer(Uri.parse(url))) inject();
        }

        @Override
        public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
            if (!request.isForMainFrame()) return;
            if (error.getErrorCode() == WebViewClient.ERROR_UNKNOWN) return;
            pageError = true;
            showError(getString(R.string.error_page, error.getDescription()));
        }

        @Override
        public void onReceivedHttpError(WebView view, WebResourceRequest request, WebResourceResponse response) {
            if (!request.isForMainFrame()) return;
            pageError = true;
            showError(getString(R.string.error_http, response.getStatusCode()));
        }

        @Override
        public void onReceivedSslError(WebView view, SslErrorHandler handler, SslError error) {
            handler.cancel();
            pageError = true;
            showError(getString(R.string.error_tls));
        }
    }

    private class Chrome extends WebChromeClient {
        @Override
        public boolean onJsAlert(WebView view, String url, String message, final JsResult result) {
            new AlertDialog.Builder(MainActivity.this)
                    .setMessage(message)
                    .setPositiveButton(android.R.string.ok, (dialog, which) -> result.confirm())
                    .setOnCancelListener(dialog -> result.cancel())
                    .show();
            return true;
        }

        @Override
        public boolean onJsConfirm(WebView view, String url, String message, final JsResult result) {
            new AlertDialog.Builder(MainActivity.this)
                    .setMessage(message)
                    .setPositiveButton(android.R.string.ok, (dialog, which) -> result.confirm())
                    .setNegativeButton(android.R.string.cancel, (dialog, which) -> result.cancel())
                    .setOnCancelListener(dialog -> result.cancel())
                    .show();
            return true;
        }

        @Override
        public boolean onShowFileChooser(WebView view, ValueCallback<Uri[]> callback, FileChooserParams params) {
            if (fileCallback != null) fileCallback.onReceiveValue(null);
            fileCallback = callback;
            Intent intent;
            try {
                intent = params.createIntent();
            } catch (Exception err) {
                intent = new Intent(Intent.ACTION_GET_CONTENT);
                intent.addCategory(Intent.CATEGORY_OPENABLE);
                intent.setType("*/*");
            }
            try {
                startActivityForResult(intent, REQ_FILE);
            } catch (Exception err) {
                fileCallback = null;
                return false;
            }
            return true;
        }
    }

    private class Bridge {
        @JavascriptInterface
        public void openSettings() {
            runOnUiThread(() -> {
                if (!isFinishing() && !isDestroyed()) showSettings();
            });
        }

        @JavascriptInterface
        public void saveToken(String token) {
            if (token == null || token.isEmpty()) return;
            prefs.edit().putString(KEY_TOKEN, token).apply();
        }

        @JavascriptInterface
        public void forgetToken() {
            prefs.edit().remove(KEY_TOKEN).apply();
        }

        @JavascriptInterface
        public void notify(String title, String body) {
            runOnUiThread(() -> {
                if (isFinishing() || isDestroyed()) return;
                if (!canNotify() && Build.VERSION.SDK_INT >= 33) {
                    requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, REQ_NOTIFY);
                    return;
                }
                postNotification(title, body);
            });
        }
    }

    @Override
    public void onBackPressed() {
        if (setupView.getVisibility() == View.VISIBLE) {
            super.onBackPressed();
            return;
        }
        if (web.canGoBack()) {
            web.goBack();
            return;
        }
        moveTaskToBack(true);
    }

    @Override
    protected void onPause() {
        CookieManager.getInstance().flush();
        web.onPause();
        super.onPause();
    }

    @Override
    protected void onResume() {
        super.onResume();
        web.onResume();
    }

    @Override
    protected void onDestroy() {
        if (web != null) {
            web.loadUrl("about:blank");
            web.removeJavascriptInterface(BRIDGE);
            web.destroy();
            web = null;
        }
        super.onDestroy();
    }
}
