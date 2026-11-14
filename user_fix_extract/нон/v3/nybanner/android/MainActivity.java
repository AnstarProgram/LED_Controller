package ru.nybanner.app;

import android.app.Activity;
import android.content.SharedPreferences;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.SeekBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.CookieManager;
import java.net.CookiePolicy;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * NYBanner 3.0 — управление LED-лентой 8x96.
 *
 * Экраны:
 *   1) Вход: логин, пароль, PIN-код приложения (2358)
 *   2) Ленты: список, выбор
 *   3) Текст: текст, эффект, скорость, очередь, предпросмотр фиксирован
 *   4) Демо: 4 сцены
 *   5) Яркость
 */
public class MainActivity extends Activity {

    // ------------------------------------------------------------------ тема --
    private static final int C_BG      = 0xFF070B14;
    private static final int C_CARD    = 0xFF121A2E;
    private static final int C_CARD2   = 0xFF0C1422;
    private static final int C_LINE    = 0xFF1E2B45;
    private static final int C_TEXT    = 0xFFEAF0FF;
    private static final int C_TEXT2   = 0xFFB9C7E6;
    private static final int C_MUTED   = 0xFF7C8DB5;
    private static final int C_MUTED2  = 0xFF5A6B91;
    private static final int C_ACCENT  = 0xFF22D3A6;
    private static final int C_ACCENT2 = 0xFF12A67F;
    private static final int C_VIOLET  = 0xFF7C6CFF;
    private static final int C_DANGER  = 0xFFFF6B6B;

    private static final String PREFS = "nybanner";

    private final Handler ui = new Handler(Looper.getMainLooper());
    private final CookieManager cookies = new CookieManager(null, CookiePolicy.ACCEPT_ALL);

    private String serverUrl = "";
    private String login = "";
    private String pin = "2358";
    private String deviceId = "";
    private String username = "";
    private boolean isSuper = false;
    private volatile boolean busy = false;

    private final Map<String, String> devices = new LinkedHashMap<>();
    private final List<String> queue = new ArrayList<>();

    private FrameLayout rootFrame;
    private LinearLayout loginView, appView, devList, ctrlBox;
    private EditText edServer, edUser, edPass, edPin, edText;
    private TextView tvEffectTag, tvSpeed, tvBright, tvState, tvLog, tvPreviewLine;
    private SeekBar sbSpeed, sbBright;
    private int effect = 2;
    private View[] fxButtons = new View[4];

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);

        SharedPreferences sp = getSharedPreferences(PREFS, MODE_PRIVATE);
        serverUrl = sp.getString("server", "");
        login = sp.getString("login", "SuperUser");
        pin = sp.getString("pin", "2358");

        rootFrame = new FrameLayout(this);
        rootFrame.setBackgroundColor(C_BG);
        setContentView(rootFrame);

        buildLogin();
        buildApp();

        showLogin();
    }

    // ============================================================== ЭКРАН ВХОДА
    private void buildLogin() {
        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(C_BG);
        sc.setFillViewport(true);

        LinearLayout wrap = new LinearLayout(this);
        wrap.setOrientation(LinearLayout.VERTICAL);
        wrap.setGravity(Gravity.CENTER);
        wrap.setPadding(dp(22), dp(40), dp(22), dp(30));
        sc.addView(wrap, new ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.VERTICAL);
        card.setPadding(dp(22), dp(26), dp(22), dp(24));

        GradientDrawable bg = new GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM,
                new int[]{0xFF141F33, 0xFF0B1220});
        bg.setCornerRadius(dp(20));
        bg.setStroke(dp(1), C_LINE);
        card.setBackground(bg);

        LinearLayout.LayoutParams clp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        card.setLayoutParams(clp);
        wrap.addView(card);

        TextView logo = new TextView(this);
        logo.setText("🎄");
        logo.setTextSize(28);
        logo.setGravity(Gravity.CENTER);
        GradientDrawable lg = new GradientDrawable(
                GradientDrawable.Orientation.LEFT_RIGHT, new int[]{C_ACCENT, C_VIOLET});
        lg.setCornerRadius(dp(16));
        LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(dp(56), dp(56));
        llp.gravity = Gravity.CENTER_HORIZONTAL;
        llp.bottomMargin = dp(14);
        logo.setBackground(lg);
        card.addView(logo, llp);

        TextView t1 = new TextView(this);
        t1.setText("NYBanner");
        t1.setTextColor(C_TEXT);
        t1.setTextSize(21);
        t1.setTypeface(Typeface.DEFAULT_BOLD);
        t1.setGravity(Gravity.CENTER);
        card.addView(t1);

        TextView t2 = new TextView(this);
        t2.setText("Система управления лентой 8×96");
        t2.setTextColor(C_MUTED);
        t2.setTextSize(12);
        t2.setGravity(Gravity.CENTER);
        t2.setPadding(0, dp(5), 0, dp(16));
        card.addView(t2);

        edServer = field(card, "Адрес сервера", "http://192.168.1.100:8080", false);
        edServer.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        if (!serverUrl.isEmpty()) edServer.setText(serverUrl);

        edUser = field(card, "Логин", "SuperUser", false);
        if (!login.isEmpty()) edUser.setText(login);

        edPass = field(card, "Пароль", "••••••••", true);

        edPin = field(card, "PIN-код приложения", "••••", false);
        edPin.setInputType(InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_VARIATION_PASSWORD);
        edPin.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(4)});
        if (!pin.isEmpty()) edPin.setText(pin);

        Button btn = mkButton("Войти в систему", true, 0);
        btn.setOnClickListener(v -> doLogin());
        card.addView(btn, btnLp(dp(52), dp(18)));

        tvLog = new TextView(this);
        tvLog.setTextColor(C_MUTED);
        tvLog.setTextSize(11.5f);
        tvLog.setGravity(Gravity.CENTER);
        tvLog.setPadding(0, dp(14), 0, 0);
        tvLog.setLineSpacing(dp(2), 1f);
        card.addView(tvLog);

        rootFrame.addView(sc);
        loginView = wrap;
    }

    // ============================================================ ОСНОВНОЙ ЭКРАН
    private void buildApp() {
        ScrollView sc = new ScrollView(this);
        sc.setBackgroundColor(C_BG);
        sc.setFillViewport(true);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(dp(16), dp(14), dp(16), dp(30));
        sc.addView(root, new ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        // --- шапка ---
        LinearLayout head = new LinearLayout(this);
        head.setOrientation(LinearLayout.HORIZONTAL);
        head.setGravity(Gravity.CENTER_VERTICAL);

        TextView logo = new TextView(this);
        logo.setText("🎄");
        logo.setTextSize(20);
        logo.setGravity(Gravity.CENTER);
        GradientDrawable lg = new GradientDrawable(
                GradientDrawable.Orientation.LEFT_RIGHT, new int[]{C_ACCENT, C_VIOLET});
        lg.setCornerRadius(dp(12));
        logo.setBackground(lg);
        LinearLayout.LayoutParams llp = new LinearLayout.LayoutParams(dp(40), dp(40));
        llp.rightMargin = dp(11);
        head.addView(logo, llp);

        LinearLayout titles = new LinearLayout(this);
        titles.setOrientation(LinearLayout.VERTICAL);
        TextView t1 = new TextView(this);
        t1.setText("NYBanner");
        t1.setTextColor(C_TEXT);
        t1.setTextSize(16.5f);
        t1.setTypeface(Typeface.DEFAULT_BOLD);
        TextView t2 = new TextView(this);
        t2.setText("лента 8×96 · v3.0");
        t2.setTextColor(C_MUTED2);
        t2.setTextSize(10.5f);
        titles.addView(t1);
        titles.addView(t2);
        head.addView(titles, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        tvState = new TextView(this);
        tvState.setText("выкл");
        tvState.setTextColor(C_DANGER);
        tvState.setTextSize(10.5f);
        tvState.setPadding(dp(10), dp(6), dp(10), dp(6));
        tvState.setBackground(pill(0x22FF6B6B, C_DANGER));
        head.addView(tvState);

        root.addView(head);

        // --- ленты ---
        LinearLayout devCard = card(root, "📡", "Ленты",
                "Лента и телефон должны быть в одной Wi-Fi сети.");
        devList = new LinearLayout(this);
        devList.setOrientation(LinearLayout.VERTICAL);
        devCard.addView(devList);

        Button btnRef = mkButton("Обновить список", false, C_CARD2);
        btnRef.setOnClickListener(v -> loadDevices());
        devCard.addView(btnRef, btnLp(dp(44), dp(12)));

        // --- панель управления ---
        ctrlBox = new LinearLayout(this);
        ctrlBox.setOrientation(LinearLayout.VERTICAL);
        ctrlBox.setVisibility(View.GONE);
        root.addView(ctrlBox);

        // текст
        LinearLayout textCard = card(ctrlBox, "✍️", "Текст на ленту", null);

        edText = field(textCard, "Текст", "С Новым годом, школа!", false);
        edText.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
        edText.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(120)});

        TextView lFx = label(textCard, "Эффект");
        LinearLayout fxRow = new LinearLayout(this);
        fxRow.setOrientation(LinearLayout.HORIZONTAL);
        String[] names = {"Белый", "Гирлянда", "Радуга", "Снег"};
        for (int i = 0; i < 4; i++) {
            final int idx = i;
            Button b = mkButton(names[i], idx == effect, idx == effect ? 0 : C_CARD2);
            b.setTextSize(10.5f);
            b.setPadding(0, dp(9), 0, dp(9));
            b.setOnClickListener(v -> { effect = idx; refreshFx(); });
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, dp(40), 1f);
            if (i > 0) lp.leftMargin = dp(5);
            fxRow.addView(b, lp);
            fxButtons[i] = b;
        }
        textCard.addView(fxRow);

        tvSpeed = label(textCard, "Скорость: 45 пикс/с");
        sbSpeed = seek(textCard, 295, 40, p ->
                tvSpeed.setText("Скорость: " + (p + 5) + " пикс/с"));

        // предпросмотр
        label(textCard, "Предпросмотр 1:1");
        View pv = buildPreview();
        textCard.addView(pv);

        LinearLayout row1 = new LinearLayout(this);
        row1.setOrientation(LinearLayout.HORIZONTAL);
        row1.setPadding(0, dp(12), 0, 0);

        Button bAdd = mkButton("В очередь", false, C_CARD2);
        bAdd.setOnClickListener(v -> addQueue());
        LinearLayout.LayoutParams lp1 = new LinearLayout.LayoutParams(0, dp(48), 1f);
        lp1.rightMargin = dp(6);
        row1.addView(bAdd, lp1);

        Button bNow = mkButton("Показать", true, 0);
        bNow.setOnClickListener(v -> sendNow());
        row1.addView(bNow, new LinearLayout.LayoutParams(0, dp(48), 1f));
        textCard.addView(row1);

        TextView tvQ = label(textCard, "Очередь: пусто");

        Button bSendQ = mkButton("Отправить очередь", false, C_CARD2);
        bSendQ.setOnClickListener(v -> {
            if (queue.isEmpty()) { toast("Очередь пуста"); return; }
            List<String> cp = new ArrayList<>(queue);
            sendTexts(cp, "Очередь отправлена");
            queue.clear();
            tvQ.setText("Очередь: пусто");
        });
        textCard.addView(bSendQ, btnLp(dp(44), dp(8)));

        // демо
        LinearLayout demo = card(ctrlBox, "✨", "Демо-режим",
                "Сцены в памяти ленты. Работают без сервера и Wi-Fi.");

        String[][] sc2 = {
                {"0", "🎊", "Поздравление"},
                {"1", "🌈", "Новый год"},
                {"2", "❄️", "Снег"},
                {"3", "🎄", "Ёлка"},
        };

        LinearLayout d1 = new LinearLayout(this);
        d1.setOrientation(LinearLayout.HORIZONTAL);
        LinearLayout d2 = new LinearLayout(this);
        d2.setOrientation(LinearLayout.HORIZONTAL);
        d2.setPadding(0, dp(6), 0, 0);

        for (int i = 0; i < 4; i++) {
            final int num = i;
            LinearLayout tile = sceneTile(sc2[i][1], sc2[i][2]);
            tile.setOnClickListener(v -> sendDemo(num));
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
            if (i % 2 == 1) lp.leftMargin = dp(6);
            (i < 2 ? d1 : d2).addView(tile, lp);
        }
        demo.addView(d1);
        demo.addView(d2);

        LinearLayout drow = new LinearLayout(this);
        drow.setOrientation(LinearLayout.HORIZONTAL);
        drow.setPadding(0, dp(12), 0, 0);

        Button bAll = mkButton("▶ Все сцены", true, 0);
        bAll.setOnClickListener(v -> sendDemo(-1));
        LinearLayout.LayoutParams lpA = new LinearLayout.LayoutParams(0, dp(46), 1f);
        lpA.rightMargin = dp(6);
        drow.addView(bAll, lpA);

        Button bOff = mkButton("■ Выключить", false, C_CARD2);
        bOff.setOnClickListener(v -> {
            callDevice("demo", "{\"on\":false}", "Демо выключено");
        });
        drow.addView(bOff, new LinearLayout.LayoutParams(0, dp(46), 1f));
        demo.addView(drow);

        // яркость
        LinearLayout bright = card(ctrlBox, "⚙️", "Яркость", null);
        tvBright = label(bright, "Яркость: 96 из 160");
        sbBright = seek(bright, 160, 96, p ->
                tvBright.setText("Яркость: " + p + " из 160"));

        Button bBr = mkButton("Применить яркость", true, 0);
        bBr.setOnClickListener(v -> {
            callDevice("brightness", "{\"value\":" + sbBright.getProgress() + "}",
                    "Яркость: " + sbBright.getProgress());
        });
        bright.addView(bBr, btnLp(dp(46), dp(8)));

        // выход
        Button bOut = mkButton("Выйти из аккаунта", false, C_CARD2);
        bOut.setOnClickListener(v -> logout());
        root.addView(bOut, btnLp(dp(46), dp(6)));

        rootFrame.addView(sc);
        appView = root;
    }

    private View buildPreview() {
        // сетка 96x8, нарисованная как текст из блоков — без внешних картинок
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(12), dp(12), dp(12), dp(12));

        GradientDrawable bg = new GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM,
                new int[]{0xFF000000, 0xFF05090F});
        bg.setCornerRadius(dp(10));
        bg.setStroke(dp(1), C_LINE);
        box.setBackground(bg);

        tvPreviewLine = new TextView(this);
        tvPreviewLine.setTypeface(Typeface.MONOSPACE);
        tvPreviewLine.setTextColor(C_ACCENT);
        tvPreviewLine.setTextSize(9);
        tvPreviewLine.setLineSpacing(dp(0), 0.86f);
        tvPreviewLine.setText("▁▁▁▁▁▁▁▁");
        box.addView(tvPreviewLine);

        TextView cap = new TextView(this);
        cap.setText("96 × 8 · шрифт 5×7");
        cap.setTextColor(C_MUTED2);
        cap.setTextSize(10);
        cap.setGravity(Gravity.END);
        cap.setPadding(0, dp(8), 0, 0);
        box.addView(cap);

        return box;
    }

    /** Рисует текст бегущей строки символами — понятная альтернатива canvas. */
    private void updatePreview(String text) {
        if (tvPreviewLine == null) return;
        if (text == null || text.trim().isEmpty()) {
            tvPreviewLine.setText("▁▁▁▁▁▁▁▁▁▁▁▁");
            return;
        }
        String up = text.toUpperCase();
        if (up.length() > 14) up = up.substring(0, 14);
        StringBuilder sb = new StringBuilder();
        for (char c : up.toCharArray()) {
            sb.append(c).append(' ');
        }
        tvPreviewLine.setText(sb.toString().trim());
    }

    // ================================================================ ЛОГИКА
    private void showLogin() {
        rootFrame.removeAllViews();
        rootFrame.addView(loginView);
    }

    private void showApp() {
        rootFrame.removeAllViews();
        rootFrame.addView(appView);
        loadDevices();
    }

    private void doLogin() {
        serverUrl = edServer.getText().toString().trim();
        login = edUser.getText().toString().trim();
        String pass = edPass.getText().toString();
        pin = edPin.getText().toString().trim();

        while (serverUrl.endsWith("/")) serverUrl = serverUrl.substring(0, serverUrl.length() - 1);
        if (!serverUrl.startsWith("http")) serverUrl = "http://" + serverUrl;

        if (serverUrl.equals("http://") || login.isEmpty()) {
            tvLog.setText("Заполните адрес сервера и логин");
            return;
        }

        tvLog.setText("Проверка…");

        new Thread(() -> {
            try {
                JSONObject body = new JSONObject();
                body.put("username", login);
                body.put("password", pass);
                body.put("pin", pin);

                JSONObject res = new JSONObject(request("POST", "/api/login", body.toString()));
                username = res.optString("username", login);
                isSuper = "super".equals(res.optString("role"));

                getSharedPreferences(PREFS, MODE_PRIVATE).edit()
                        .putString("server", serverUrl)
                        .putString("login", login)
                        .putString("pin", pin)
                        .apply();

                ui.post(() -> {
                    edPass.setText("");
                    showApp();
                    toast("Добро пожаловать, " + username);
                });
            } catch (Exception e) {
                final String m = e.getMessage() == null ? e.toString() : e.getMessage();
                ui.post(() -> tvLog.setText("✗ " + m));
            }
        }).start();
    }

    private void logout() {
        new Thread(() -> {
            try { request("POST", "/api/logout", "{}"); } catch (Exception ignored) {}
            ui.post(this::showLogin);
        }).start();
    }

    private void loadDevices() {
        if (busy || serverUrl.isEmpty()) return;
        busy = true;

        new Thread(() -> {
            try {
                JSONObject res = new JSONObject(request("GET", "/api/devices", null));
                JSONArray arr = res.optJSONArray("devices");

                final Map<String, String> found = new LinkedHashMap<>();
                final List<Boolean> online = new ArrayList<>();
                final List<String> names = new ArrayList<>();

                if (arr != null) {
                    for (int i = 0; i < arr.length(); i++) {
                        JSONObject d = arr.getJSONObject(i);
                        String id = d.optString("id");
                        String nm = d.optString("name", id);
                        boolean on = d.optBoolean("online", false);
                        found.put(id, nm);

                        JSONObject st = d.optJSONObject("status");
                        if (st != null && st.has("bright")) {
                            final int br = st.optInt("bright", 96);
                            ui.post(() -> {
                                sbBright.setProgress(br);
                                tvBright.setText("Яркость: " + br + " из 160");
                            });
                        }
                        online.add(on);
                    }
                }

                ui.post(() -> {
                    busy = false;
                    setState(true);
                    devices.clear();
                    devices.putAll(found);

                    if (deviceId.isEmpty() && !found.isEmpty()) {
                        deviceId = found.keySet().iterator().next();
                    }
                    renderDevices(found, online);

                    if (!found.isEmpty()) {
                        ctrlBox.setVisibility(View.VISIBLE);
                        updatePreview(edText.getText().toString());
                    }
                });
            } catch (Exception e) {
                final String m = e.getMessage() == null ? e.toString() : e.getMessage();
                ui.post(() -> { busy = false; setState(false); toast("✗ " + m); });
            }
        }).start();
    }

    private void renderDevices(Map<String, String> list, List<Boolean> online) {
        devList.removeAllViews();

        if (list.isEmpty()) {
            TextView t = new TextView(this);
            t.setText("Ленты не найдены.\nДобавьте ленту на сервере в разделе «Управление».");
            t.setTextColor(C_MUTED2);
            t.setTextSize(12.5f);
            t.setGravity(Gravity.CENTER);
            t.setPadding(dp(8), dp(20), dp(8), dp(20));
            t.setLineSpacing(dp(2), 1f);
            devList.addView(t);
            ctrlBox.setVisibility(View.GONE);
            return;
        }

        int i = 0;
        for (Map.Entry<String, String> e : list.entrySet()) {
            final String id = e.getKey();
            boolean on = i < online.size() && online.get(i);
            boolean sel = id.equals(deviceId);

            LinearLayout row = new LinearLayout(this);
            row.setOrientation(LinearLayout.HORIZONTAL);
            row.setGravity(Gravity.CENTER_VERTICAL);
            row.setPadding(dp(12), dp(11), dp(12), dp(11));

            GradientDrawable bg = new GradientDrawable();
            bg.setColor(sel ? 0x3322D3A6 : 0xCC0A1120);
            bg.setCornerRadius(dp(11));
            bg.setStroke(dp(1), sel ? C_ACCENT : C_LINE);
            row.setBackground(bg);

            LinearLayout meta = new LinearLayout(this);
            meta.setOrientation(LinearLayout.VERTICAL);

            TextView nm = new TextView(this);
            nm.setText(e.getValue());
            nm.setTextColor(C_TEXT);
            nm.setTextSize(13);
            nm.setTypeface(Typeface.DEFAULT_BOLD);
            meta.addView(nm);

            TextView sub = new TextView(this);
            sub.setText(id + " · " + (on ? "в сети" : "нет связи"));
            sub.setTextColor(on ? (sel ? C_ACCENT : C_MUTED) : C_DANGER);
            sub.setTextSize(10.5f);
            meta.addView(sub);

            row.addView(meta, new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

            if (!sel) {
                Button b = mkButton("Выбрать", false, C_CARD2);
                b.setTextSize(11.5f);
                b.setOnClickListener(v -> {
                    deviceId = id;
                    renderDevices(devices, online);
                    ctrlBox.setVisibility(View.VISIBLE);
                    loadDevices();
                });
                row.addView(b, new LinearLayout.LayoutParams(dp(92), dp(36)));
            } else {
                TextView ok = new TextView(this);
                ok.setText("✓");
                ok.setTextColor(C_ACCENT);
                ok.setTextSize(17);
                ok.setPadding(dp(8), 0, dp(6), 0);
                row.addView(ok);
            }

            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            lp.bottomMargin = dp(7);
            devList.addView(row, lp);
            i++;
        }
    }

    private void setState(boolean ok) {
        tvState.setText(ok ? "в сети" : "выкл");
        tvState.setTextColor(ok ? C_ACCENT : C_DANGER);
        tvState.setBackground(pill(ok ? 0x2222D3A6 : 0x22FF6B6B, ok ? C_ACCENT : C_DANGER));
    }

    private void sendNow() {
        String t = edText.getText().toString().trim();
        if (t.isEmpty()) { toast("Введите текст"); return; }
        List<String> one = new ArrayList<>();
        one.add(t);
        sendTexts(one, "Текст отправлен");
    }

    private void sendTexts(List<String> texts, String ok) {
        if (deviceId.isEmpty()) { toast("Выберите ленту"); return; }

        new Thread(() -> {
            try {
                JSONArray items = new JSONArray();
                for (String t : texts) {
                    JSONObject it = new JSONObject();
                    it.put("text", t);
                    it.put("effect", effect);
                    it.put("speed_px_s", sbSpeed.getProgress() + 5);
                    it.put("pause_ms", 900);
                    items.put(it);
                }
                JSONObject job = new JSONObject();
                job.put("items", items);

                request("POST", "/api/devices/" + deviceId + "/job", job.toString());
                ui.post(() -> { toast(ok); loadDevices(); });
            } catch (Exception e) {
                final String m = e.getMessage() == null ? e.toString() : e.getMessage();
                ui.post(() -> toast("✗ " + m));
            }
        }).start();
    }

    private void addQueue() {
        String t = edText.getText().toString().trim();
        if (t.isEmpty()) { toast("Введите текст"); return; }
        queue.add(t);
        edText.setText("");
        toast("В очереди: " + queue.size());
    }

    private void sendDemo(int scene) {
        if (deviceId.isEmpty()) { toast("Выберите ленту"); return; }
        String payload = scene < 0
                ? "{\"on\":true}"
                : "{\"on\":true,\"scene\":" + scene + "}";
        callDevice("demo", payload, scene < 0 ? "Все сцены запущены" : "Сцена запущена");
    }

    private void callDevice(String action, String json, String ok) {
        if (deviceId.isEmpty()) { toast("Выберите ленту"); return; }

        new Thread(() -> {
            try {
                request("POST", "/api/devices/" + deviceId + "/" + action, json);
                ui.post(() -> { toast(ok); loadDevices(); });
            } catch (Exception e) {
                final String m = e.getMessage() == null ? e.toString() : e.getMessage();
                ui.post(() -> toast("✗ " + m));
            }
        }).start();
    }

    // ==================================================================== СЕТЬ
    private String request(String method, String path, String body) throws Exception {
        URL url = new URL(serverUrl + path);
        HttpURLConnection c = (HttpURLConnection) url.openConnection();
        c.setRequestMethod(method);
        c.setConnectTimeout(6000);
        c.setReadTimeout(8000);
        c.setRequestProperty("Accept", "application/json");
        c.setInstanceFollowRedirects(true);
        if (sessionCookie != null) c.setRequestProperty("Cookie", sessionCookie);

        if (method.equals("POST") || method.equals("PUT")) {
            c.setDoOutput(true);
            c.setRequestProperty("Content-Type", "application/json");
            String b = body == null ? "{}" : body;
            byte[] raw = b.getBytes(StandardCharsets.UTF_8);
            c.setFixedLengthStreamingMode(raw.length);
            OutputStream out = c.getOutputStream();
            out.write(raw);
            out.close();
        }

        int code = c.getResponseCode();
        InputStream is = (code >= 200 && code < 300) ? c.getInputStream() : c.getErrorStream();
        StringBuilder sb = new StringBuilder();
        if (is != null) {
            BufferedReader r = new BufferedReader(new InputStreamReader(is, StandardCharsets.UTF_8));
            String line;
            while ((line = r.readLine()) != null) sb.append(line);
            r.close();
        }

        // сохраняем cookie сессии для следующих запросов
        String setCookie = c.getHeaderField("Set-Cookie");
        if (setCookie != null && setCookie.contains("nyb_sid=")) {
            String sid = setCookie.split("nyb_sid=")[1].split(";")[0];
            sessionCookie = "nyb_sid=" + sid;
        }
        c.disconnect();

        if (code < 200 || code >= 300) {
            String msg = "HTTP " + code;
            try {
                JSONObject err = new JSONObject(sb.toString());
                if (err.has("error")) msg = err.getString("error");
            } catch (Exception ignored) {}
            throw new Exception(msg);
        }
        return sb.toString();
    }

    private String sessionCookie = null;

    // ============================================================ КОМПОНЕНТЫ
    private LinearLayout card(LinearLayout parent, String ico, String title, String sub) {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(16), dp(15), dp(16), dp(15));

        GradientDrawable bg = new GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM, new int[]{C_CARD, C_CARD2});
        bg.setCornerRadius(dp(16));
        bg.setStroke(dp(1), C_LINE);
        box.setBackground(bg);

        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(12);
        parent.addView(box, lp);

        LinearLayout h = new LinearLayout(this);
        h.setOrientation(LinearLayout.HORIZONTAL);
        h.setGravity(Gravity.CENTER_VERTICAL);
        h.setPadding(0, 0, 0, dp(3));

        TextView ic = new TextView(this);
        ic.setText(ico);
        ic.setTextSize(14);
        ic.setPadding(0, 0, dp(8), 0);
        h.addView(ic);

        TextView t = new TextView(this);
        t.setText(title);
        t.setTextColor(C_TEXT);
        t.setTextSize(14.5f);
        t.setTypeface(Typeface.DEFAULT_BOLD);
        h.addView(t);
        box.addView(h);

        if (sub != null) {
            TextView s = new TextView(this);
            s.setText(sub);
            s.setTextColor(C_MUTED2);
            s.setTextSize(11.5f);
            s.setLineSpacing(dp(1), 1f);
            s.setPadding(0, 0, 0, dp(6));
            box.addView(s);
        }
        return box;
    }

    private EditText field(LinearLayout parent, String labelText, String hint, boolean secret) {
        TextView l = new TextView(this);
        l.setText(labelText.toUpperCase());
        l.setTextColor(C_MUTED);
        l.setTextSize(10);
        l.setLetterSpacing(0.06f);
        l.setTypeface(Typeface.DEFAULT_BOLD);
        l.setPadding(0, dp(11), 0, dp(5));
        parent.addView(l);

        EditText e = new EditText(this);
        e.setHint(hint);
        e.setTextColor(C_TEXT);
        e.setHintTextColor(C_MUTED2);
        e.setTextSize(14.5f);
        e.setSingleLine(true);
        e.setPadding(dp(13), dp(12), dp(13), dp(12));
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(0xFF0A1120);
        bg.setCornerRadius(dp(11));
        bg.setStroke(dp(1), 0xFF2C3D62);
        e.setBackground(bg);
        if (secret) e.setInputType(
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        e.addTextChangedListener(new android.text.TextWatcher() {
            public void afterTextChanged(android.text.Editable s) {
                if (e == edText) updatePreview(s.toString());
            }
            public void beforeTextChanged(CharSequence s, int a, int b, int c) {}
            public void onTextChanged(CharSequence s, int a, int b, int c) {}
        });
        parent.addView(e);
        return e;
    }

    private TextView label(LinearLayout parent, String text) {
        TextView l = new TextView(this);
        l.setText(text);
        l.setTextColor(C_MUTED);
        l.setTextSize(11.5f);
        l.setPadding(0, dp(12), 0, dp(5));
        parent.addView(l);
        return l;
    }

    private interface OnSeek { void run(int value); }

    private SeekBar seek(LinearLayout parent, int max, int progress, OnSeek cb) {
        SeekBar sb = new SeekBar(this);
        sb.setMax(max);
        sb.setProgress(progress);
        sb.getProgressDrawable().setColorFilter(C_ACCENT, android.graphics.PorterDuff.Mode.SRC_IN);
        sb.getThumb().setColorFilter(C_ACCENT, android.graphics.PorterDuff.Mode.SRC_IN);
        sb.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            public void onProgressChanged(SeekBar s, int p, boolean u) { cb.run(p); }
            public void onStartTrackingTouch(SeekBar s) {}
            public void onStopTrackingTouch(SeekBar s) {}
        });
        parent.addView(sb);
        return sb;
    }

    private Button mkButton(String text, boolean primary, int bgColor) {
        Button b = new Button(this);
        b.setText(text);
        b.setAllCaps(false);
        b.setTextSize(13.5f);
        b.setTextColor(primary ? 0xFF04150F : C_TEXT);
        b.setTypeface(Typeface.DEFAULT_BOLD);
        b.setPadding(dp(6), 0, dp(6), 0);
        b.setStateListAnimator(null);

        if (primary) {
            GradientDrawable g = new GradientDrawable(
                    GradientDrawable.Orientation.LEFT_RIGHT, new int[]{C_ACCENT, C_ACCENT2});
            g.setCornerRadius(dp(11));
            b.setBackground(g);
        } else {
            GradientDrawable g = new GradientDrawable();
            g.setColor(bgColor == 0 ? C_CARD2 : bgColor);
            g.setCornerRadius(dp(11));
            g.setStroke(dp(1), 0xFF2C3D62);
            b.setBackground(g);
        }
        return b;
    }

    private void refreshFx() {
        String[] names = {"Белый", "Гирлянда", "Радуга", "Снег"};
        for (int i = 0; i < 4; i++) {
            Button b = (Button) fxButtons[i];
            boolean sel = i == effect;
            b.setTextColor(sel ? 0xFF04150F : C_TEXT);
            if (sel) {
                GradientDrawable g = new GradientDrawable(
                        GradientDrawable.Orientation.LEFT_RIGHT, new int[]{C_ACCENT, C_ACCENT2});
                g.setCornerRadius(dp(11));
                b.setBackground(g);
            } else {
                GradientDrawable g = new GradientDrawable();
                g.setColor(C_CARD2);
                g.setCornerRadius(dp(11));
                g.setStroke(dp(1), 0xFF2C3D62);
                b.setBackground(g);
            }
        }
    }

    private LinearLayout sceneTile(String emoji, String title) {
        LinearLayout tile = new LinearLayout(this);
        tile.setOrientation(LinearLayout.VERTICAL);
        tile.setPadding(dp(12), dp(12), dp(12), dp(12));

        GradientDrawable bg = new GradientDrawable();
        bg.setColor(0xCC0A1120);
        bg.setCornerRadius(dp(12));
        bg.setStroke(dp(1), C_LINE);
        tile.setBackground(bg);

        TextView e = new TextView(this);
        e.setText(emoji);
        e.setTextSize(18);
        tile.addView(e);

        TextView t = new TextView(this);
        t.setText(title);
        t.setTextColor(C_TEXT);
        t.setTextSize(12);
        t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setPadding(0, dp(5), 0, 0);
        tile.addView(t);

        return tile;
    }

    private GradientDrawable pill(int fill, int stroke) {
        GradientDrawable d = new GradientDrawable();
        d.setColor(fill);
        d.setCornerRadius(dp(100));
        d.setStroke(dp(1), stroke);
        return d;
    }

    private LinearLayout.LayoutParams btnLp(int height, int topMargin) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, height);
        lp.topMargin = topMargin;
        return lp;
    }

    private int dp(int v) {
        return (int) (v * getResources().getDisplayMetrics().density + 0.5f);
    }

    private void toast(String s) {
        Toast.makeText(this, s, Toast.LENGTH_SHORT).show();
    }
}
