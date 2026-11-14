// =============================================================================
//  NYBANNER ESP32 v3.0 — бегущая строка 8x96 на трёх матрицах WS2812B
//  Файл: nybanner_esp32.txt   (переименовать в nybanner_esp32.ino)
// =============================================================================
//
//  НОВОЕ В 3.0
//   * Настройка по BLUETOOTH: имя Wi-Fi, пароль и адрес сервера задаются
//     с телефона за 20 секунд — без точки доступа и без перепрошивки.
//   * OTA-обновление по Wi-Fi: командой OTA:<ссылка> или через ArduinoOTA.
//   * PIN-код ленты, защита команд, автообнаружение в сети.
//   * Демо-режим со встроенными сценами (работает без сети).
//   * Повтор последнего задания при потере связи с сервером.
//
//  ЖЕЛЕЗО
//   ESP32 DevKit V1, 3 x WS2812B 32x8 (768 пикселей), БП 5 В.
//   Данные: GPIO18 -> 74AHCT125 -> резистор 330..470 Ом -> DIN панели 1
//           DOUT 1 -> DIN 2,  DOUT 2 -> DIN 3
//
//  БИБЛИОТЕКИ
//   FastLED 3.9.15, ArduinoJson 7.x
//   Плата: esp32 by Espressif Systems
//
//  ПЕРВЫЙ ЗАПУСК
//   1) Включите ленту. Она ищет Wi-Fi из настроек.
//   2) Не нашла -> поднимает точку доступа NY-BANNER-SETUP (адрес 192.168.4.1).
//   3) Или подключитесь по Bluetooth: имя NY-BANNER, пароль 1234,
//      и отправьте строку:  WIFI:ИмяСети|Пароль
// =============================================================================

#include <WiFi.h>
#include <HTTPClient.h>
#include <WebServer.h>
#include <WiFiUdp.h>
#include <Preferences.h>
#include <LittleFS.h>
#include <ArduinoJson.h>
#include <FastLED.h>
#include <BluetoothSerial.h>
#include <ArduinoOTA.h>
#include <Update.h>
#include <freertos/FreeRTOS.h>
#include <freertos/task.h>
#include <freertos/semphr.h>

#define FW_VERSION "3.0"

// =============================================================================
//                          НАСТРОЙКА ПАНЕЛЕЙ
// =============================================================================
#define PANEL_W        32
#define PANEL_H        8
#define PANEL_COUNT    3
#define SCREEN_W       (PANEL_W * PANEL_COUNT)   // 96
#define SCREEN_H       PANEL_H                   // 8
#define LED_COUNT      (SCREEN_W * SCREEN_H)     // 768
#define DATA_PIN       18

// Порядок панелей слева направо. Если стоят наоборот — {2,1,0}.
static const uint8_t PANEL_ORDER[PANEL_COUNT] = {0, 1, 2};

// Разводка цепочки внутри панели (подбирается тестом).
#define MAP_SERPENTINE  1   // змейкой (обычно так)
#define MAP_STRAIGHT    0   // каждая строка слева направо
#define MAP_VERTICAL    2   // цепочка по столбцам
#define PANEL_MAP       MAP_SERPENTINE

static const bool PANEL_FLIP_X[PANEL_COUNT] = {false, false, false};
static const bool PANEL_FLIP_Y[PANEL_COUNT] = {false, false, false};

#define LED_ORDER       GRB   // если красный/зелёный наоборот — RGB

// =============================================================================
//                          ЯРКОСТЬ И ЭФФЕКТЫ
// =============================================================================
#define DEFAULT_BRIGHTNESS   96
#define MAX_BRIGHTNESS       160     // верхний предел, защита питания

#define EFFECT_WHITE     0
#define EFFECT_GARLAND   1
#define EFFECT_RAINBOW   2
#define EFFECT_SNOW      3

// =============================================================================
//                    СЕТЬ, BLUETOOTH, ПОРТЫ, PIN
// =============================================================================
#define HTTP_PORT            80
#define DISCOVERY_PORT       8766
#define BT_NAME              "NY-BANNER"
#define BT_PIN               "1234"
#define OTA_HOSTNAME         "nybanner"
#define OTA_PASSWORD         "nybanner-ota"

#define DEF_WIFI_SSID   "SCHOOL-WIFI"
#define DEF_WIFI_PASS   "CHANGE_ME"
#define DEF_SERVER_URL  ""
#define DEF_DEVICE_ID   "banner-01"
#define DEF_DEV_TOKEN   "CHANGE_ME_TOKEN"
#define DEF_PIN         "0000"

#define WIFI_TRY_MS         25000
#define AP_MODE_MS          900000
#define POLL_INTERVAL_MS    3000
#define STATUS_INTERVAL_MS  15000
#define HTTP_TIMEOUT_MS     4000
#define FPS                 30
#define JOB_FILE            "/job.json"

#define SRC_SERVER  0
#define SRC_LOCAL   1

// =============================================================================
//                              СТРУКТУРЫ
// =============================================================================
struct JobItem {
  String  text;
  uint8_t effect;
  float   speed;
  uint16_t pauseMs;
};

struct Job {
  uint32_t version = 0;
  bool     repeat  = true;
  bool     demo    = false;
  JobItem  items[16];
  uint8_t  count   = 0;
};

// =============================================================================
//                              ГЛОБАЛЬНЫЕ
// =============================================================================
CRGB     leds[LED_COUNT];
uint16_t coordMap[LED_COUNT];

Preferences      prefs;
WebServer        httpServer(HTTP_PORT);
WiFiUDP          udp;
BluetoothSerial  SerialBT;
bool             btReady = false;

String  wifiSsid, wifiPass, serverUrl, deviceId, devToken;
String  deviceName = "NY-BANNER";
String  pinCode = DEF_PIN;
uint8_t brightness = DEFAULT_BRIGHTNESS;

SemaphoreHandle_t jobMutex = nullptr;
Job      curJob;
uint32_t localJobVersion = 0;

volatile uint8_t  source = SRC_SERVER;
volatile bool     apMode = false;
uint32_t apModeSince = 0;
uint32_t lastPoll = 0, lastStatusMs = 0;
volatile uint32_t lastServerOkMs = 0;
volatile bool     otaActive = false;

uint16_t itemIdx = 0;
float    scrollX = 0.0f;
uint32_t waitUntil = 0, nextFrameMs = 0;

// =============================================================================
//                          КАРТА СВЕТОДИОДОВ
// =============================================================================
void buildCoordMap() {
  uint16_t base = 0;
  for (uint8_t p = 0; p < PANEL_COUNT; p++) {
    for (uint16_t y = 0; y < SCREEN_H; y++) {
      for (uint16_t x = 0; x < SCREEN_W; x++) {
        if (x / PANEL_W != p) continue;
        uint16_t lx = x % PANEL_W;
        uint16_t ly = y;
        if (PANEL_FLIP_X[p]) lx = PANEL_W - 1 - lx;
        if (PANEL_FLIP_Y[p]) ly = PANEL_H - 1 - ly;
#if PANEL_MAP == MAP_SERPENTINE
        uint16_t local = ly * PANEL_W + ((ly & 1) ? (PANEL_W - 1 - lx) : lx);
#elif PANEL_MAP == MAP_STRAIGHT
        uint16_t local = ly * PANEL_W + lx;
#else
        uint16_t local = lx * PANEL_H + ((lx & 1) ? (PANEL_H - 1 - ly) : ly);
#endif
        coordMap[y * SCREEN_W + x] = base + local;
      }
    }
    base += PANEL_W * PANEL_H;
  }

  for (uint16_t y = 0; y < SCREEN_H; y++) {
    for (uint8_t logical = 0; logical < PANEL_COUNT; logical++) {
      uint8_t physical = PANEL_ORDER[logical];
      if (physical == logical) continue;
      for (uint16_t lx = 0; lx < PANEL_W; lx++) {
        uint16_t a = y * SCREEN_W + physical * PANEL_W + lx;
        uint16_t b = y * SCREEN_W + logical  * PANEL_W + lx;
        uint16_t t = coordMap[a];
        coordMap[a] = coordMap[b];
        coordMap[b] = t;
      }
    }
  }
}

inline void putPixel(int16_t x, int16_t y, CRGB c) {
  if (x < 0 || x >= SCREEN_W || y < 0 || y >= SCREEN_H) return;
  leds[coordMap[y * SCREEN_W + x]] = c;
}

// =============================================================================
//                             ШРИФТ 5x7
// =============================================================================
struct Glyph { uint16_t cp; uint8_t cols[5]; };

static const Glyph FONT[] = {
  {U' ', {0x00,0x00,0x00,0x00,0x00}},
  {U'!', {0x00,0x00,0x5F,0x00,0x00}},
  {U'"', {0x00,0x07,0x00,0x07,0x00}},
  {U'#', {0x14,0x7F,0x14,0x7F,0x14}},
  {U'%', {0x23,0x13,0x08,0x64,0x62}},
  {U'&', {0x36,0x49,0x55,0x22,0x50}},
  {U'\'',{0x00,0x05,0x03,0x00,0x00}},
  {U'(', {0x00,0x1C,0x22,0x41,0x00}},
  {U')', {0x00,0x41,0x22,0x1C,0x00}},
  {U'*', {0x14,0x08,0x3E,0x08,0x14}},
  {U'+', {0x08,0x08,0x3E,0x08,0x08}},
  {U',', {0x00,0x50,0x30,0x00,0x00}},
  {U'-', {0x08,0x08,0x08,0x08,0x08}},
  {U'.', {0x00,0x60,0x60,0x00,0x00}},
  {U'/', {0x20,0x10,0x08,0x04,0x02}},
  {U'0', {0x3E,0x51,0x49,0x45,0x3E}},
  {U'1', {0x00,0x42,0x7F,0x40,0x00}},
  {U'2', {0x42,0x61,0x51,0x49,0x46}},
  {U'3', {0x21,0x41,0x45,0x4B,0x32}},
  {U'4', {0x18,0x14,0x12,0x7F,0x10}},
  {U'5', {0x27,0x45,0x45,0x45,0x39}},
  {U'6', {0x3C,0x4A,0x49,0x49,0x30}},
  {U'7', {0x01,0x71,0x09,0x05,0x03}},
  {U'8', {0x36,0x49,0x49,0x49,0x36}},
  {U'9', {0x06,0x49,0x49,0x29,0x1E}},
  {U':', {0x00,0x36,0x36,0x00,0x00}},
  {U';', {0x00,0x56,0x36,0x00,0x00}},
  {U'<', {0x08,0x14,0x22,0x41,0x00}},
  {U'=', {0x14,0x14,0x14,0x14,0x14}},
  {U'>', {0x00,0x41,0x22,0x14,0x08}},
  {U'?', {0x02,0x01,0x51,0x09,0x06}},
  {U'A', {0x7E,0x11,0x11,0x11,0x7E}},
  {U'B', {0x7F,0x49,0x49,0x49,0x36}},
  {U'C', {0x3E,0x41,0x41,0x41,0x22}},
  {U'D', {0x7F,0x41,0x41,0x22,0x1C}},
  {U'E', {0x7F,0x49,0x49,0x49,0x41}},
  {U'F', {0x7F,0x09,0x09,0x09,0x01}},
  {U'G', {0x3E,0x41,0x49,0x49,0x7A}},
  {U'H', {0x7F,0x08,0x08,0x08,0x7F}},
  {U'I', {0x00,0x41,0x7F,0x41,0x00}},
  {U'J', {0x20,0x40,0x41,0x3F,0x01}},
  {U'K', {0x7F,0x08,0x14,0x22,0x41}},
  {U'L', {0x7F,0x40,0x40,0x40,0x40}},
  {U'M', {0x7F,0x02,0x0C,0x02,0x7F}},
  {U'N', {0x7F,0x04,0x08,0x10,0x7F}},
  {U'O', {0x3E,0x41,0x41,0x41,0x3E}},
  {U'P', {0x7F,0x09,0x09,0x09,0x06}},
  {U'Q', {0x3E,0x41,0x51,0x21,0x5E}},
  {U'R', {0x7F,0x09,0x19,0x29,0x46}},
  {U'S', {0x46,0x49,0x49,0x49,0x31}},
  {U'T', {0x01,0x01,0x7F,0x01,0x01}},
  {U'U', {0x3F,0x40,0x40,0x40,0x3F}},
  {U'V', {0x1F,0x20,0x40,0x20,0x1F}},
  {U'W', {0x7F,0x20,0x18,0x20,0x7F}},
  {U'X', {0x63,0x14,0x08,0x14,0x63}},
  {U'Y', {0x07,0x08,0x70,0x08,0x07}},
  {U'Z', {0x61,0x51,0x49,0x45,0x43}},
  {U'[', {0x00,0x7F,0x41,0x41,0x00}},
  {U']', {0x00,0x41,0x41,0x7F,0x00}},
  {U'_', {0x40,0x40,0x40,0x40,0x40}},
  {U'|', {0x00,0x00,0x7F,0x00,0x00}},
  // ---- кириллица, заглавные ----
  {U'А', {0x7E,0x11,0x11,0x11,0x7E}},
  {U'Б', {0x7F,0x49,0x49,0x49,0x31}},
  {U'В', {0x7F,0x49,0x49,0x49,0x36}},
  {U'Г', {0x7F,0x09,0x01,0x01,0x01}},
  {U'Д', {0x7E,0x02,0x02,0x7E,0x01}},
  {U'Е', {0x7F,0x49,0x49,0x49,0x41}},
  {U'Ё', {0x7F,0x4B,0x49,0x4B,0x41}},
  {U'Ж', {0x22,0x14,0x7F,0x14,0x22}},
  {U'З', {0x26,0x49,0x49,0x49,0x36}},
  {U'И', {0x7F,0x10,0x08,0x04,0x7F}},
  {U'Й', {0x7D,0x12,0x0A,0x06,0x7F}},
  {U'К', {0x7F,0x08,0x14,0x22,0x41}},
  {U'Л', {0x7C,0x02,0x01,0x01,0x7E}},
  {U'М', {0x7F,0x02,0x0C,0x02,0x7F}},
  {U'Н', {0x7F,0x08,0x08,0x08,0x7F}},
  {U'О', {0x3E,0x41,0x41,0x41,0x3E}},
  {U'П', {0x7F,0x01,0x01,0x01,0x7F}},
  {U'Р', {0x7F,0x09,0x09,0x09,0x06}},
  {U'С', {0x3E,0x41,0x41,0x41,0x22}},
  {U'Т', {0x01,0x01,0x7F,0x01,0x01}},
  {U'У', {0x47,0x28,0x10,0x08,0x07}},
  {U'Ф', {0x1C,0x22,0x7F,0x22,0x1C}},
  {U'Х', {0x63,0x14,0x08,0x14,0x63}},
  {U'Ц', {0x7F,0x40,0x40,0x40,0xFF}},
  {U'Ч', {0x07,0x08,0x08,0x08,0x7F}},
  {U'Ш', {0x7F,0x40,0x40,0x40,0x7F}},
  {U'Щ', {0x7F,0x40,0x40,0x40,0xFF}},
  {U'Ъ', {0x01,0x7F,0x41,0x41,0x3E}},
  {U'Ы', {0x7F,0x41,0x3E,0x08,0x7F}},
  {U'Ь', {0x7F,0x41,0x3E,0x00,0x00}},
  {U'Э', {0x22,0x41,0x49,0x49,0x36}},
  {U'Ю', {0x7F,0x08,0x3E,0x41,0x3E}},
  {U'Я', {0x46,0x29,0x19,0x09,0x7F}},
  // ---- кириллица, строчные ----
  {U'а', {0x20,0x54,0x54,0x54,0x78}},
  {U'б', {0x7E,0x09,0x09,0x09,0x06}},
  {U'в', {0x74,0x54,0x54,0x54,0x38}},
  {U'г', {0x7C,0x04,0x04,0x04,0x04}},
  {U'д', {0x7C,0x04,0x04,0x7C,0x02}},
  {U'е', {0x38,0x54,0x54,0x54,0x38}},
  {U'ё', {0x38,0x56,0x55,0x56,0x38}},
  {U'ж', {0x44,0x28,0x7C,0x28,0x44}},
  {U'з', {0x48,0x54,0x54,0x54,0x24}},
  {U'и', {0x7C,0x20,0x10,0x08,0x7C}},
  {U'й', {0x7C,0x22,0x12,0x0A,0x7C}},
  {U'к', {0x7C,0x10,0x28,0x44,0x00}},
  {U'л', {0x7C,0x04,0x04,0x04,0x78}},
  {U'м', {0x7C,0x08,0x10,0x08,0x7C}},
  {U'н', {0x7C,0x10,0x10,0x10,0x7C}},
  {U'о', {0x38,0x44,0x44,0x44,0x38}},
  {U'п', {0x7C,0x04,0x04,0x04,0x7C}},
  {U'р', {0x7C,0x14,0x14,0x14,0x08}},
  {U'с', {0x38,0x44,0x44,0x44,0x24}},
  {U'т', {0x04,0x04,0x7C,0x04,0x04}},
  {U'у', {0x4C,0x30,0x10,0x10,0x0C}},
  {U'ф', {0x08,0x38,0x54,0x38,0x08}},
  {U'х', {0x44,0x28,0x10,0x28,0x44}},
  {U'ц', {0x7C,0x40,0x40,0x7C,0x80}},
  {U'ч', {0x0C,0x10,0x10,0x10,0x7C}},
  {U'ш', {0x7C,0x40,0x40,0x40,0x7C}},
  {U'щ', {0x7C,0x40,0x40,0x40,0xFE}},
  {U'ъ', {0x04,0x7C,0x40,0x40,0x7C}},
  {U'ы', {0x7C,0x40,0x7C,0x10,0x7C}},
  {U'ь', {0x7C,0x40,0x7C,0x00,0x00}},
  {U'э', {0x24,0x44,0x54,0x54,0x38}},
  {U'ю', {0x7C,0x10,0x38,0x44,0x38}},
  {U'я', {0x44,0x2C,0x14,0x14,0x7C}},
  {U'№', {0x7F,0x04,0x7F,0x48,0x78}},
  {U'—', {0x14,0x14,0x14,0x14,0x14}},
  {U'«', {0x08,0x14,0x22,0x00,0x00}},
  {U'»', {0x00,0x22,0x14,0x08,0x00}},
};
static const size_t FONT_N = sizeof(FONT) / sizeof(FONT[0]);

const uint8_t* glyphFor(uint16_t cp) {
  for (size_t i = 0; i < FONT_N; i++) {
    if (FONT[i].cp == cp) return FONT[i].cols;
  }
  if (cp >= U'а' && cp <= U'я') return glyphFor(cp - 0x20);
  if (cp >= U'А' && cp <= U'Я') return glyphFor(cp + 0x20);
  if (cp >= U'a' && cp <= U'z') return glyphFor(cp - 32);
  if (cp >= U'A' && cp <= U'Z') return glyphFor(cp + 32);
  return FONT[0].cols;
}

// =============================================================================
//                        РИСОВАНИЕ ТЕКСТА
// =============================================================================
#define GLYPH_W     5
#define CHAR_STEP   6
#define TEXT_ROW    0

uint32_t textWidthPx(const String& s) {
  uint32_t n = 0;
  for (size_t i = 0; i < s.length(); ) {
    uint8_t c = (uint8_t)s[i];
    if (c < 0x80) i += 1;
    else if ((c >> 5) == 0x6) i += 2;
    else if ((c >> 4) == 0xE) i += 3;
    else i += 1;
    n += CHAR_STEP;
  }
  return n;
}

void drawText(const String& s, float offsetPx) {
  float xf = -offsetPx;
  size_t i = 0, n = s.length();

  while (i < n) {
    uint8_t c = (uint8_t)s[i];
    uint16_t cp = 0;
    if (c < 0x80) { cp = c; i += 1; }
    else if ((c >> 5) == 0x6 && i + 1 < n) {
      cp = ((c & 0x1F) << 6) | ((uint8_t)s[i + 1] & 0x3F); i += 2;
    } else if ((c >> 4) == 0xE && i + 2 < n) {
      cp = ((c & 0x0F) << 12) | (((uint8_t)s[i + 1] & 0x3F) << 6) | ((uint8_t)s[i + 2] & 0x3F);
      i += 3;
    } else { cp = '?'; i += 1; }

    int16_t x0 = (int16_t)(xf + 0.5f);
    if (x0 > -GLYPH_W && x0 < SCREEN_W) {
      const uint8_t* g = glyphFor(cp);
      for (uint8_t col = 0; col < GLYPH_W; col++) {
        uint8_t bits = g[col];
        for (uint8_t row = 0; row < 7; row++) {
          if (bits & (1 << row)) putPixel(x0 + col, TEXT_ROW + row, CRGB::White);
        }
      }
    }
    xf += CHAR_STEP;
    if (xf > SCREEN_W) break;
  }
}

// =============================================================================
//                              ЭФФЕКТЫ
// =============================================================================
void applyEffect(CRGB* buffer, uint8_t eff, uint32_t t) {
  for (uint16_t y = 0; y < SCREEN_H; y++) {
    for (uint16_t x = 0; x < SCREEN_W; x++) {
      uint16_t idx = coordMap[y * SCREEN_W + x];
      uint8_t v = buffer[idx].r;
      if (!v) continue;

      switch (eff) {
        case EFFECT_GARLAND: {
          bool on  = ((t / 300) % 2) == 0;
          bool red = ((x / 4) % 2) == 0;
          buffer[idx] = red ? CRGB(on ? v : v / 4, 0, 0)
                            : CRGB(0, on ? v : v / 4, 0);
          break;
        }
        case EFFECT_RAINBOW: {
          CHSV hsv((uint8_t)(x * 3 + (t / 20)), 255, v);
          CRGB rgb;
          hsv2rgb_rainbow(hsv, rgb);
          buffer[idx] = rgb;
          break;
        }
        case EFFECT_SNOW: {
          buffer[idx] = CRGB(v / 4, v / 2, v);
          break;
        }
        default:
          buffer[idx] = CRGB(v, v, v);
          break;
      }
    }
  }
}

// =============================================================================
//                          ДЕМО-РЕЖИМ
// =============================================================================
struct DemoItem { const char* text; uint8_t effect; float speed; };

static const DemoItem DEMO_PLAYLIST[] = {
  {"ШКОЛА ПОЗДРАВЛЯЕТ",    EFFECT_GARLAND, 45},
  {"С НОВЫМ ГОДОМ 2027!", EFFECT_RAINBOW, 55},
  {"СНЕГ  СНЕГ  СНЕГ",     EFFECT_SNOW,    35},
  {"ЁЛКА ЖИВАЯ!",         EFFECT_WHITE,   40},
};
static const uint8_t DEMO_N = sizeof(DEMO_PLAYLIST) / sizeof(DEMO_PLAYLIST[0]);

volatile bool    demoMode = false;
volatile uint8_t demoIdx = 0;

// =============================================================================
//                              ХРАНЕНИЕ
// =============================================================================
void loadSettings() {
  prefs.begin("nybanner", true);
  wifiSsid   = prefs.getString("ssid",  DEF_WIFI_SSID);
  wifiPass   = prefs.getString("pass",  DEF_WIFI_PASS);
  serverUrl  = prefs.getString("srv",   DEF_SERVER_URL);
  deviceId   = prefs.getString("dev",   DEF_DEVICE_ID);
  devToken   = prefs.getString("token", DEF_DEV_TOKEN);
  deviceName = prefs.getString("name",  "NY-BANNER");
  pinCode    = prefs.getString("pin",   DEF_PIN);
  brightness = prefs.getUChar("br",     DEFAULT_BRIGHTNESS);
  source     = (uint8_t)prefs.getUChar("src", SRC_SERVER);
  demoMode   = prefs.getBool("demo", false);
  prefs.end();
  if (brightness > MAX_BRIGHTNESS) brightness = MAX_BRIGHTNESS;
  if (pinCode.length() != 4) pinCode = DEF_PIN;
}

void saveSettings() {
  prefs.begin("nybanner", false);
  prefs.putString("ssid",  wifiSsid);
  prefs.putString("pass",  wifiPass);
  prefs.putString("srv",   serverUrl);
  prefs.putString("dev",   deviceId);
  prefs.putString("token", devToken);
  prefs.putString("name",  deviceName);
  prefs.putString("pin",   pinCode);
  prefs.putUChar("br",     brightness);
  prefs.putUChar("src",    source);
  prefs.putBool("demo",    demoMode);
  prefs.end();
}

bool pinRequired() { return pinCode != "0000"; }

// Успешный ввод PIN запоминается на PIN_SESSION_MS — дальше команды идут
// без кода. Это нужно для Bluetooth: там нет заголовка X-Pin, и приложение
// один раз шлёт "AUTH:<код>", после чего может работать как раньше.
uint32_t pinUnlockedUntil = 0;

bool checkPin() {
  if (!pinRequired()) return true;
  if (millis() < pinUnlockedUntil) return true;
  String given;
  if (httpServer.hasHeader("X-Pin")) given = httpServer.header("X-Pin");
  if (given.isEmpty() && httpServer.hasArg("pin")) given = httpServer.arg("pin");
  given.trim();
  if (given == pinCode) {
    pinUnlockedUntil = millis() + PIN_SESSION_MS;
    return true;
  }
  return false;
}

bool parseJob(const String& json, Job& out) {
  JsonDocument doc;
  DeserializationError err = deserializeJson(doc, json);
  if (err) { Serial.printf("JSON: %s\n", err.c_str()); return false; }

  Job tmp;
  tmp.version = doc["version"] | 0;
  tmp.repeat  = doc["repeat"]  | true;
  tmp.demo    = doc["demo"]    | false;

  JsonArray items = doc["items"].as<JsonArray>();
  if (!items.isNull()) {
    for (JsonObject it : items) {
      if (tmp.count >= 16) break;
      const char* text = it["text"] | "";
      JobItem& dst = tmp.items[tmp.count];
      dst.text = String(text);
      if (dst.text.isEmpty()) continue;
      dst.effect = (uint8_t)constrain((int)(it["effect"] | 0), 0, 3);
      dst.speed  = (float)(it["speed_px_s"] | 40.0);
      if (dst.speed < 5)   dst.speed = 5;
      if (dst.speed > 300) dst.speed = 300;
      dst.pauseMs = (uint16_t)constrain((int)(it["pause_ms"] | 800), 0, 10000);
      tmp.count++;
    }
  }
  if (!tmp.count && !tmp.demo) return false;
  out = tmp;
  return true;
}

bool saveJobToFlash(const String& json) {
  File f = LittleFS.open(JOB_FILE, "w");
  if (!f) return false;
  size_t written = f.print(json);
  f.close();
  return written == json.length();
}

bool loadJobFromFlash(String& json) {
  File f = LittleFS.open(JOB_FILE, "r");
  if (!f) return false;
  json = f.readString();
  f.close();
  return json.length() > 2;
}

void applyNewJob(const Job& fresh) {
  xSemaphoreTake(jobMutex, portMAX_DELAY);
  curJob = fresh;
  localJobVersion = fresh.version;
  xSemaphoreGive(jobMutex);
  demoMode = fresh.demo;
  itemIdx = 0;
  scrollX = -(float)SCREEN_W;
  waitUntil = 0;
}

// =============================================================================
//                        OTA-ОБНОВЛЕНИЕ
// =============================================================================
bool otaFromUrl(const String& url) {
  if (WiFi.status() != WL_CONNECTED) return false;

  otaActive = true;
  HTTPClient http;
  http.setConnectTimeout(10000);
  http.setTimeout(30000);
  if (!http.begin(url)) { otaActive = false; return false; }

  int code = http.GET();
  if (code != 200) {
    Serial.printf("OTA: HTTP %d\n", code);
    http.end();
    otaActive = false;
    return false;
  }

  int len = http.getSize();
  if (len <= 0) {
    Serial.println("OTA: неизвестный размер файла");
    http.end();
    otaActive = false;
    return false;
  }

  if (!Update.begin(len)) {
    Serial.println("OTA: недостаточно места");
    http.end();
    otaActive = false;
    return false;
  }

  WiFiClient* stream = http.getStreamPtr();
  size_t written = Update.writeStream(*stream);

  if (written == (size_t)len && Update.end()) {
    Serial.println("OTA: успешно, перезагрузка");
    http.end();
    delay(300);
    ESP.restart();
    return true;
  }

  Serial.printf("OTA: ошибка, записано %u из %d\n", (unsigned)written, len);
  Update.printError(Serial);
  http.end();
  otaActive = false;
  return false;
}

void setupOTA() {
  ArduinoOTA.setHostname(OTA_HOSTNAME);
  ArduinoOTA.setPassword(OTA_PASSWORD);
  ArduinoOTA.onStart([]() {
    otaActive = true;
    Serial.println("OTA: начало");
  });
  ArduinoOTA.onEnd([]() {
    Serial.println("OTA: готово");
  });
  ArduinoOTA.onError([](ota_error_t e) {
    otaActive = false;
    Serial.printf("OTA error %u\n", e);
  });
  ArduinoOTA.begin();
}

// =============================================================================
//                              СТРАНИЦЫ
// =============================================================================
static const char PAGE_STYLE[] PROGMEM =
  "<style>*{box-sizing:border-box}"
  "body{margin:0;font-family:system-ui,-apple-system,'Segoe UI',Roboto,sans-serif;"
  "background:#070B14;color:#EAF0FF;padding:18px;line-height:1.6}"
  ".card{background:#121A2E;border:1px solid #22304F;border-radius:16px;padding:18px;margin:0 0 14px}"
  "h1{font-size:20px;margin:0 0 4px}h2{font-size:14px;margin:0 0 12px;color:#8296C4;"
  "text-transform:uppercase;letter-spacing:.6px;font-size:11px}"
  "label{display:block;font-size:11px;color:#8296C4;margin:12px 0 5px;text-transform:uppercase;"
  "letter-spacing:.5px;font-weight:600}"
  "input{width:100%;padding:12px;border-radius:10px;border:1px solid #2C3D62;"
  "background:#0A1120;color:#fff;font-size:15px}"
  "button{width:100%;margin-top:14px;padding:13px;border-radius:10px;border:0;"
  "background:linear-gradient(135deg,#22D3A6,#12A67F);color:#04150F;font-size:15px;"
  "font-weight:700;cursor:pointer}"
  ".muted{color:#7E90BC;font-size:12.5px}"
  ".pill{display:inline-block;padding:4px 11px;border-radius:99px;font-size:11px;"
  "background:#0A1120;border:1px solid #22304F;font-family:ui-monospace,monospace}"
  "</style>";

String htmlEscape(const String& s) {
  String r;
  for (size_t i = 0; i < s.length(); i++) {
    char c = s[i];
    if (c == '<') r += "&lt;";
    else if (c == '>') r += "&gt;";
    else if (c == '&') r += "&amp;";
    else if (c == '"') r += "&quot;";
    else r += c;
  }
  return r;
}

void handleRoot() {
  String page = FPSTR(PAGE_STYLE);

  if (apMode) {
    page += "<h1>Настройка ленты</h1>";
    page += "<div class='card'><span class='pill'>PIN " + pinCode + "</span>";
    page += "<p class='muted'>Задайте сеть и адрес сервера. Или настройте по Bluetooth.</p>";
    page += "<form method=post action=/save>";
    page += "<label>Wi-Fi сеть</label><input name=ssid value='" + htmlEscape(wifiSsid) + "'>";
    page += "<label>Пароль Wi-Fi</label><input name=pass type=password>";
    page += "<label>Адрес сервера</label><input name=srv value='" + htmlEscape(serverUrl) + "' placeholder='http://192.168.1.100:8080'>";
    page += "<label>ID ленты</label><input name=dev value='" + htmlEscape(deviceId) + "'>";
    page += "<label>Токен</label><input name=token value='" + htmlEscape(devToken) + "'>";
    page += "<label>Имя ленты</label><input name=name value='" + htmlEscape(deviceName) + "'>";
    page += "<label>Яркость 0..160</label><input name=br type=number min=0 max=160 value='" + String(brightness) + "'>";
    page += "<button>Сохранить и перезагрузить</button></form></div>";
    httpServer.send(200, "text/html; charset=utf-8", page);
    return;
  }

  page += "<h1>" + htmlEscape(deviceName) + "</h1>";
  page += "<p class='muted'>" + WiFi.localIP().toString() + "</p>";
  page += "<div class='card'><h2>Состояние</h2>";
  page += "<p class='muted'>Прошивка: <b>" FW_VERSION "</b><br>";
  page += "Задание: v" + String(localJobVersion) + "<br>";
  page += String("Демо: ") + (demoMode ? "включено" : "выключено") + "<br>";
  page += String("Источник: ") + (source == SRC_SERVER ? "сервер" : "локально") + "<br>";
  page += String("PIN: ") + (pinRequired() ? "защищено" : "без пароля") + "<br>";
  page += String("Bluetooth: ") + (btReady ? BT_NAME " (пароль " BT_PIN ")" : "выключен") + "</p>";
  page += "<p class='muted'>Управление — в приложении или на сервере.</p></div>";
  httpServer.send(200, "text/html; charset=utf-8", page);
}

void handleSave() {
  if (!apMode) { httpServer.send(403, "text/plain", "forbidden"); return; }

  String ssid  = httpServer.arg("ssid");
  String pass  = httpServer.arg("pass");
  String srv   = httpServer.arg("srv");
  String dev   = httpServer.arg("dev");
  String token = httpServer.arg("token");
  String name  = httpServer.arg("name");
  int    br    = httpServer.arg("br").toInt();

  ssid.trim(); srv.trim(); dev.trim(); token.trim(); name.trim();
  if (ssid.isEmpty() || dev.isEmpty()) {
    httpServer.send(400, "text/html; charset=utf-8",
                    "<meta charset=utf-8><h3>Заполните сеть и ID ленты</h3>");
    return;
  }

  wifiSsid = ssid;
  if (!pass.isEmpty()) wifiPass = pass;
  serverUrl = srv;
  deviceId  = dev;
  devToken  = token;
  if (!name.isEmpty()) deviceName = name;
  brightness = (uint8_t)constrain(br, 0, MAX_BRIGHTNESS);
  saveSettings();

  httpServer.send(200, "text/html; charset=utf-8",
                  "<meta charset=utf-8><h3>Сохранено. Перезагрузка…</h3>");
  delay(700);
  ESP.restart();
}

// =============================================================================
//                         HTTP-API ЛЕНТЫ
// =============================================================================
void handleStatus() {
  JsonDocument doc;
  doc["fw"]        = FW_VERSION;
  doc["name"]      = deviceName;
  doc["id"]        = deviceId;
  doc["w"]         = SCREEN_W;
  doc["h"]         = SCREEN_H;
  doc["version"]   = localJobVersion;
  doc["demo"]      = demoMode;
  doc["source"]    = (source == SRC_SERVER) ? "server" : "local";
  doc["pin_req"]   = pinRequired();
  doc["bright"]    = brightness;
  doc["ip"]        = WiFi.localIP().toString();
  doc["rssi"]      = WiFi.RSSI();
  doc["heap"]      = ESP.getFreeHeap();
  doc["uptime_s"]  = (uint32_t)(millis() / 1000);
  doc["bt"]        = btReady;
  doc["ota"]       = otaActive;
  doc["server_ok"] = lastServerOkMs != 0;

  String out;
  serializeJson(doc, out);
  httpServer.sendHeader("Access-Control-Allow-Origin", "*");
  httpServer.send(200, "application/json; charset=utf-8", out);
}

void handleGetJob() {
  if (!checkPin()) { httpServer.send(403, "text/plain", "bad pin"); return; }

  JsonDocument doc;
  doc["version"] = localJobVersion;
  doc["demo"]    = demoMode;
  JsonArray arr = doc["items"].to<JsonArray>();

  xSemaphoreTake(jobMutex, portMAX_DELAY);
  for (uint8_t i = 0; i < curJob.count; i++) {
    JsonObject o = arr.add<JsonObject>();
    o["text"]       = curJob.items[i].text;
    o["effect"]     = curJob.items[i].effect;
    o["speed_px_s"] = curJob.items[i].speed;
    o["pause_ms"]   = curJob.items[i].pauseMs;
  }
  xSemaphoreGive(jobMutex);

  String out;
  serializeJson(doc, out);
  httpServer.send(200, "application/json; charset=utf-8", out);
}

void handlePostJob() {
  if (!checkPin()) { httpServer.send(403, "text/plain", "bad pin"); return; }

  String body = httpServer.arg("plain");
  Job fresh;
  if (!parseJob(body, fresh)) {
    httpServer.send(400, "text/plain", "bad json");
    return;
  }

  if (fresh.version == 0) {
    fresh.version = localJobVersion + 1;
    JsonDocument doc;
    if (deserializeJson(doc, body) == DeserializationError::Ok) {
      doc["version"] = fresh.version;
      String fixed;
      serializeJson(doc, fixed);
      body = fixed;
    }
  }

  applyNewJob(fresh);
  saveJobToFlash(body);
  source = SRC_LOCAL;
  saveSettings();
  Serial.printf("Задание по Wi-Fi: v%u, пунктов %u\n", fresh.version, fresh.count);
  httpServer.send(200, "application/json; charset=utf-8",
                  "{\"ok\":true,\"version\":" + String(fresh.version) + "}");
}

void handleOptions() {
  httpServer.sendHeader("Access-Control-Allow-Origin", "*");
  httpServer.sendHeader("Access-Control-Allow-Headers", "Content-Type, X-Pin");
  httpServer.sendHeader("Access-Control-Allow-Methods", "GET, POST, OPTIONS");
  httpServer.send(204);
}

void handleCommand() {
  if (!checkPin()) { httpServer.send(403, "text/plain", "bad pin"); return; }

  String cmd = httpServer.arg("plain");
  if (cmd.isEmpty() && httpServer.hasArg("cmd")) cmd = httpServer.arg("cmd");
  cmd.trim();
  if (cmd.isEmpty()) { httpServer.send(400, "text/plain", "empty"); return; }

  String result = runCommand(cmd);
  httpServer.send(200, "text/plain; charset=utf-8", result);
}

// =============================================================================
//                       КОМАНДЫ (HTTP, Bluetooth)
// =============================================================================
String runCommand(String cmd) {
  String up = cmd;
  up.toUpperCase();

  if (up.startsWith("TEXT:")) {
    String t = cmd.substring(5);
    t.trim();
    if (t.isEmpty()) return "ERR: empty";

    Job j;
    j.version = localJobVersion + 1;
    j.repeat = true;
    j.demo = false;
    j.count = 1;
    j.items[0].text = t;
    xSemaphoreTake(jobMutex, portMAX_DELAY);
    uint8_t eff = curJob.count ? curJob.items[0].effect : EFFECT_RAINBOW;
    xSemaphoreGive(jobMutex);
    j.items[0].effect = eff;
    j.items[0].speed = 40;
    j.items[0].pauseMs = 1000;
    applyNewJob(j);
    return "OK";
  }

  if (up.startsWith("EFFECT:")) {
    int e = constrain(cmd.substring(7).toInt(), 0, 3);
    xSemaphoreTake(jobMutex, portMAX_DELAY);
    for (uint8_t i = 0; i < curJob.count; i++) curJob.items[i].effect = (uint8_t)e;
    xSemaphoreGive(jobMutex);
    return String("OK effect=") + e;
  }

  if (up.startsWith("BRIGHT:")) {
    brightness = (uint8_t)constrain(cmd.substring(7).toInt(), 0, MAX_BRIGHTNESS);
    saveSettings();
    return String("OK bright=") + brightness;
  }

  if (up.startsWith("SPEED:")) {
    float s = cmd.substring(6).toFloat();
    if (s < 5) s = 5;
    if (s > 300) s = 300;
    xSemaphoreTake(jobMutex, portMAX_DELAY);
    for (uint8_t i = 0; i < curJob.count; i++) curJob.items[i].speed = s;
    xSemaphoreGive(jobMutex);
    return String("OK speed=") + String(s, 0);
  }

  if (up.startsWith("DEMO:")) {
    String v = up.substring(5);
    demoMode = (v == "1" || v == "ON" || v == "TRUE");
    demoIdx = 0;
    itemIdx = 0;
    scrollX = -(float)SCREEN_W;
    waitUntil = 0;
    saveSettings();
    return demoMode ? "OK demo=on" : "OK demo=off";
  }

  if (up.startsWith("DEMON:")) {
    int n = constrain(cmd.substring(6).toInt(), 0, DEMO_N - 1);
    demoMode = true;
    demoIdx = (uint8_t)n;
    itemIdx = 0;
    scrollX = -(float)SCREEN_W;
    waitUntil = 0;
    saveSettings();
    return String("OK demo=") + n;
  }

  if (up.startsWith("PIN:")) {
    String v = cmd.substring(4);
    v.trim();
    if (v.length() != 4 || v.toInt() < 0) return "ERR: pin 4 digits";
    pinCode = v;
    saveSettings();
    return String("OK pin=") + pinCode;
  }

  if (up.startsWith("SRC:")) {
    String v = up.substring(4);
    if (v == "SERVER") source = SRC_SERVER;
    else if (v == "LOCAL") source = SRC_LOCAL;
    else return "ERR: SRC:SERVER|LOCAL";
    saveSettings();
    return source == SRC_SERVER ? "OK src=server" : "OK src=local";
  }

  if (up.startsWith("NAME:")) {
    deviceName = cmd.substring(5);
    deviceName.trim();
    if (deviceName.isEmpty()) return "ERR: empty";
    saveSettings();
    return "OK name=" + deviceName;
  }

  if (up.startsWith("SERVER:")) {
    serverUrl = cmd.substring(7);
    serverUrl.trim();
    if (serverUrl.isEmpty()) return "ERR: empty";
    saveSettings();
    return "OK server=" + serverUrl;
  }

  if (up.startsWith("DEVID:")) {
    deviceId = cmd.substring(6);
    deviceId.trim();
    if (deviceId.isEmpty()) return "ERR: empty";
    saveSettings();
    return "OK id=" + deviceId;
  }

  if (up.startsWith("TOKEN:")) {
    devToken = cmd.substring(6);
    devToken.trim();
    saveSettings();
    return "OK token saved";
  }

  if (up.startsWith("WIFI:")) {
    String v = cmd.substring(5);
    int p = v.indexOf('|');
    if (p < 0) return "ERR: WIFI:ssid|pass";
    String s = v.substring(0, p);
    String pw = v.substring(p + 1);
    s.trim();
    if (s.isEmpty()) return "ERR: empty ssid";

    wifiSsid = s;
    wifiPass = pw;
    saveSettings();

    WiFi.disconnect();
    WiFi.begin(wifiSsid.c_str(), wifiPass.c_str());

    uint32_t t0 = millis();
    while (WiFi.status() != WL_CONNECTED && millis() - t0 < 15000) delay(200);

    if (WiFi.status() == WL_CONNECTED) {
      return "OK wifi=" + wifiSsid + " ip=" + WiFi.localIP().toString();
    }
    return "ERR: wifi timeout";
  }

  if (up.startsWith("OTA:")) {
    String u = cmd.substring(4);
    u.trim();
    if (!u.startsWith("http")) return "ERR: OTA:http://...";
    if (!btReady) { /* запускаем без ожидания на BT */ }
    otaFromUrl(u);   // при успехе плата перезагружается
    return "ERR: ota failed";
  }

  if (up == "STATUS") {
    return "state=" + String(demoMode ? "DEMO" : "JOB") +
           " fw=" FW_VERSION +
           " ver=" + String(localJobVersion) +
           " src=" + String(source == SRC_SERVER) +
           " bright=" + String(brightness) +
           " pin=" + (pinRequired() ? "on" : "off") +
           " ip=" + WiFi.localIP().toString() +
           " rssi=" + String(WiFi.RSSI());
  }

  if (up == "INFO") {
    return "NYB|" + WiFi.localIP().toString() + "|" + deviceName + "|" +
           String(pinRequired() ? 1 : 0) + "|" FW_VERSION "|" + deviceId;
  }

  if (up == "REBOOT") {
    delay(200);
    ESP.restart();
    return "OK";
  }

  return "ERR: unknown";
}

// =============================================================================
//                       BLUETOOTH-НАСТРОЙКА
// =============================================================================
static String btLine;

void btPoll() {
  if (!btReady) return;
  while (SerialBT.available()) {
    char c = SerialBT.read();
    if (c == '\n' || c == '\r') {
      if (btLine.length()) {
        btLine.trim();
        if (btLine.length()) {
          Serial.println("BT: " + btLine);
          String r = runCommand(btLine);
          SerialBT.println(r);
          Serial.println("BT> " + r);
        }
        btLine = "";
      }
    } else if (btLine.length() < 400) {
      btLine += c;
    }
  }
}

void setupBluetooth() {
  SerialBT.setPin(BT_PIN, (uint8_t)strlen(BT_PIN));
  btReady = SerialBT.begin(BT_NAME);         // режим ведомого устройства
  if (btReady) {
    Serial.print("BT: ");
    Serial.print(BT_NAME);
    Serial.print("  PIN ");
    Serial.println(BT_PIN);
  } else {
    Serial.println("BT: не запустился (продолжаем без него)");
  }
}

// =============================================================================
//                        АВТООБНАРУЖЕНИЕ (UDP)
// =============================================================================
void pollDiscovery() {
  int size = udp.parsePacket();
  if (size <= 0) return;

  char buf[64] = {0};
  int n = udp.read(buf, sizeof(buf) - 1);
  if (n <= 0) return;

  String req = String(buf);
  req.trim();
  req.toUpperCase();
  if (req != "NYB_DISCOVER" && req != "NYB_DISCOVER_V1") return;

  String reply = "NYB|" + WiFi.localIP().toString() + "|" + deviceName + "|" +
                 String(pinRequired() ? 1 : 0) + "|" FW_VERSION "|" + deviceId;

  udp.beginPacket(udp.remoteIP(), udp.remotePort());
  udp.write((const uint8_t*)reply.c_str(), reply.length());
  udp.endPacket();
}

// =============================================================================
//                       ОБМЕН С ПК-СЕРВЕРОМ
// =============================================================================
bool httpGetJob(uint32_t knownVersion, String& outBody, bool& noChange) {
  HTTPClient http;
  String url = serverUrl;
  while (url.endsWith("/")) url.remove(url.length() - 1);
  url += "/api/device/" + deviceId + "/job?ver=" + String(knownVersion);

  http.setConnectTimeout(HTTP_TIMEOUT_MS);
  http.setTimeout(HTTP_TIMEOUT_MS);
  http.setReuse(false);
  if (!http.begin(url)) return false;
  http.addHeader("X-Device-Token", devToken);

  int code = http.GET();
  bool ok = false;
  noChange = false;

  if (code == 200) {
    outBody = http.getString();
    ok = outBody.length() > 2;
  } else if (code == 204 || code == 304) {
    noChange = true;
  } else if (code == 401 || code == 403) {
    Serial.println("Сервер отклонил токен");
  } else if (code > 0) {
    Serial.printf("HTTP %d\n", code);
  }
  http.end();
  return ok || noChange;
}

void httpPostStatus() {
  HTTPClient http;
  String url = serverUrl;
  while (url.endsWith("/")) url.remove(url.length() - 1);
  url += "/api/device/" + deviceId + "/status";

  http.setConnectTimeout(HTTP_TIMEOUT_MS);
  http.setTimeout(HTTP_TIMEOUT_MS);
  if (!http.begin(url)) return;
  http.addHeader("Content-Type", "application/json");
  http.addHeader("X-Device-Token", devToken);

  String body = "{\"version\":" + String(localJobVersion) +
                ",\"demo\":" + String(demoMode ? "true" : "false") +
                ",\"rssi\":" + String(WiFi.RSSI()) +
                ",\"heap\":" + String(ESP.getFreeHeap()) +
                ",\"fw\":\"" FW_VERSION "\"" +
                ",\"uptime_s\":" + String(millis() / 1000) + "}";

  int code = http.POST(body);
  if (code == 200) lastServerOkMs = millis() ? millis() : 1;
  http.end();
}

bool fetchAndApplyJob() {
  uint32_t known;
  xSemaphoreTake(jobMutex, portMAX_DELAY);
  known = localJobVersion;
  xSemaphoreGive(jobMutex);

  String body;
  bool noChange = false;
  if (!httpGetJob(known, body, noChange)) return false;
  if (noChange) { lastServerOkMs = millis() ? millis() : 1; return true; }

  Job fresh;
  if (!parseJob(body, fresh)) {
    Serial.println("Задание отклонено: некорректные данные");
    return false;
  }

  saveJobToFlash(body);
  applyNewJob(fresh);
  lastServerOkMs = millis() ? millis() : 1;
  Serial.printf("Задание с сервера: v%u, пунктов %u\n", fresh.version, fresh.count);
  return true;
}

void netTask(void*) {
  for (;;) {
    if (!apMode && !otaActive && WiFi.status() == WL_CONNECTED) {
      uint32_t now = millis();
      if (source == SRC_SERVER && !serverUrl.isEmpty()) {
        if (now - lastPoll >= POLL_INTERVAL_MS) {
          lastPoll = now;
          fetchAndApplyJob();
        }
        if (now - lastStatusMs >= STATUS_INTERVAL_MS) {
          lastStatusMs = now;
          httpPostStatus();
        }
      }
    }
    vTaskDelay(pdMS_TO_TICKS(200));
  }
}

// =============================================================================
//                              ЭКРАНЫ
// =============================================================================
void showSplash(const char* text, uint8_t eff) {
  fill_solid(leds, LED_COUNT, CRGB::Black);
  uint32_t tw = textWidthPx(String(text));
  int32_t off = (tw < SCREEN_W) ? (int32_t)((SCREEN_W - tw) / 2) : 0;
  drawText(String(text), -(float)off);
  applyEffect(leds, eff, millis());
  FastLED.setBrightness(brightness);
  FastLED.show();
}

void startAccessPoint() {
  apMode = true;
  apModeSince = millis();
  WiFi.mode(WIFI_AP_STA);
  WiFi.softAP("NY-BANNER-SETUP");
  Serial.print("AP: NY-BANNER-SETUP  http://");
  Serial.println(WiFi.softAPIP());
}

// =============================================================================
//                                 SETUP
// =============================================================================
void setup() {
  Serial.begin(115200);
  delay(250);
  Serial.println("\n== NY-BANNER ESP32 v" FW_VERSION " ==");

  buildCoordMap();

  FastLED.addLeds<WS2812B, DATA_PIN, LED_ORDER>(leds, LED_COUNT);
  FastLED.setBrightness(brightness);
  FastLED.setMaxPowerInVoltsAndMilliamps(5, 12000);
  FastLED.clear(true);

  if (!LittleFS.begin(true)) Serial.println("LittleFS: ошибка");
  loadSettings();

  jobMutex = xSemaphoreCreateMutex();
  if (!jobMutex) { Serial.println("Нет мьютекса"); ESP.restart(); }

  String saved;
  if (loadJobFromFlash(saved)) {
    Job j;
    if (parseJob(saved, j)) {
      curJob = j;
      localJobVersion = j.version;
    }
  }

  showSplash("NY-BANNER", EFFECT_RAINBOW);
  delay(300);

  // Bluetooth поднимаем всегда — через него удобнее всего настраивать
  setupBluetooth();

  WiFi.mode(WIFI_STA);
  WiFi.setSleep(false);
  WiFi.begin(wifiSsid.c_str(), wifiPass.c_str());

  showSplash("SETUP: BT " BT_NAME, EFFECT_GARLAND);

  uint32_t t0 = millis();
  while (WiFi.status() != WL_CONNECTED && millis() - t0 < WIFI_TRY_MS) {
    delay(250);
    Serial.print(".");
    btPoll();                 // во время ожидания сети можно настраивать по BT
  }
  Serial.println();

  if (WiFi.status() == WL_CONNECTED) {
    Serial.print("IP: ");
    Serial.println(WiFi.localIP());
    showSplash("SET OK", EFFECT_GARLAND);
    delay(300);
    setupOTA();
    xTaskCreatePinnedToCore(netTask, "net", 8192, nullptr, 1, nullptr, 0);
  } else {
    Serial.println("Wi-Fi нет -> точка доступа настройки");
    startAccessPoint();
  }

  httpServer.on("/", HTTP_GET, handleRoot);
  httpServer.on("/save", HTTP_POST, handleSave);
  httpServer.on("/api/status", HTTP_GET, handleStatus);
  httpServer.on("/api/job", HTTP_GET, handleGetJob);
  httpServer.on("/api/job", HTTP_POST, handlePostJob);
  httpServer.on("/api/command", HTTP_POST, handleCommand);
  httpServer.on("/api/status", HTTP_OPTIONS, handleOptions);
  httpServer.on("/api/job", HTTP_OPTIONS, handleOptions);
  httpServer.on("/api/command", HTTP_OPTIONS, handleOptions);
  httpServer.onNotFound([]() { httpServer.send(404, "text/plain", "not found"); });
  httpServer.begin();

  udp.begin(DISCOVERY_PORT);

  if (!curJob.count && !demoMode) {
    demoMode = true;
    Serial.println("Нет задания: включён демо-режим");
  }

  itemIdx = 0;
  scrollX = -(float)SCREEN_W;
  waitUntil = 0;
  nextFrameMs = millis();
}

// =============================================================================
//                                  LOOP
// =============================================================================
void loop() {
  httpServer.handleClient();
  btPoll();                       // Bluetooth работает всегда

  if (otaActive) return;          // во время прошивки экран не трогаем

  if (WiFi.status() == WL_CONNECTED) {
    ArduinoOTA.handle();
    if (!apMode) pollDiscovery();
  }

  uint32_t now = millis();

  if (apMode) {
    if (now - lastPoll > 900) {
      lastPoll = now;
      fill_solid(leds, LED_COUNT, CRGB::Black);
      drawText("192.168.4.1", 0);
      FastLED.setBrightness(brightness);
      FastLED.show();
    }
    if (now - apModeSince > AP_MODE_MS) ESP.restart();
    return;
  }

  if (now < nextFrameMs) return;

  static uint32_t lastFrameUs = micros();
  uint32_t nowUs = micros();
  uint32_t dtUs = nowUs - lastFrameUs;
  lastFrameUs = nowUs;
  nextFrameMs = now + (1000 / FPS);

  String   text;
  uint8_t  eff = EFFECT_WHITE;
  float    speed = 40;
  uint16_t pauseMs = 800;
  uint8_t  count = 0;
  bool     repeat = true;

  if (demoMode) {
    uint8_t i = demoIdx % DEMO_N;
    text    = DEMO_PLAYLIST[i].text;
    eff     = DEMO_PLAYLIST[i].effect;
    speed   = DEMO_PLAYLIST[i].speed;
    pauseMs = 700;
    count   = 1;
    repeat  = true;
  } else {
    xSemaphoreTake(jobMutex, portMAX_DELAY);
    count  = curJob.count;
    repeat = curJob.repeat;
    if (count) {
      JobItem& it = curJob.items[itemIdx % count];
      text    = it.text;
      eff     = it.effect;
      speed   = it.speed;
      pauseMs = it.pauseMs;
    }
    xSemaphoreGive(jobMutex);
  }

  fill_solid(leds, LED_COUNT, CRGB::Black);

  if (count && now >= waitUntil) {
    drawText(text, scrollX);
    applyEffect(leds, eff, now);

    scrollX += speed * (dtUs / 1000000.0f);

    float finished = (float)textWidthPx(text);
    if (scrollX > finished) {
      scrollX = -(float)SCREEN_W;
      waitUntil = now + pauseMs;

      if (demoMode) {
        demoIdx = (demoIdx + 1) % DEMO_N;
      } else if (itemIdx + 1 >= count) {
        itemIdx = repeat ? 0 : count - 1;
      } else {
        itemIdx++;
      }
    }
  }

  FastLED.setBrightness(brightness);
  FastLED.show();
}
