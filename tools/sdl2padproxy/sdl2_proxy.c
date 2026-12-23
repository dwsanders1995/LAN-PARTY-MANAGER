/*
 * 32-bit SDL2.dll controller-filter proxy for LAN Party Launcher split screen.
 *
 * When LPM_PAD_INDEX is set to a non-negative integer k (0..3), this proxy
 * exposes ONLY real SDL joystick/gamecontroller index k as virtual index 0,
 * and drops joystick/controller events from every other controller.
 * When LPM_PAD_INDEX is unset or invalid, all calls pass straight through
 * to SDL2_real.dll unchanged.
 */

#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    uint8_t data[16];
} SDL_JoystickGUID;

typedef struct {
    uint32_t type;
    uint32_t timestamp;
    int32_t  which;
    uint8_t  padding[44];
} SDL_Event;

/* SDL2 event type constants */
#define SDL_JOYAXISMOTION           0x600
#define SDL_JOYBALLMOTION           0x601
#define SDL_JOYHATMOTION            0x602
#define SDL_JOYBUTTONDOWN           0x603
#define SDL_JOYBUTTONUP             0x604
#define SDL_JOYDEVICEADDED          0x605
#define SDL_JOYDEVICEREMOVED        0x606
#define SDL_JOYBATTERYUPDATED       0x607

#define SDL_CONTROLLERAXISMOTION     0x650
#define SDL_CONTROLLERBUTTONDOWN     0x651
#define SDL_CONTROLLERBUTTONUP       0x652
#define SDL_CONTROLLERDEVICEADDED    0x653
#define SDL_CONTROLLERDEVICEREMOVED  0x654
#define SDL_CONTROLLERDEVICEREMAPPED 0x655
#define SDL_CONTROLLERTOUCHPADDOWN   0x656
#define SDL_CONTROLLERTOUCHPADMOTION 0x657
#define SDL_CONTROLLERTOUCHPADUP     0x658
#define SDL_CONTROLLERSENSORUPDATE   0x659

#define SDL_ADDEVENT  0
#define SDL_PEEKEVENT 1
#define SDL_GETEVENT  2

typedef int              (__cdecl *fn_NumJoysticks)(void);
typedef int              (__cdecl *fn_IsGameController)(int);
typedef void *           (__cdecl *fn_GameControllerOpen)(int);
typedef void *           (__cdecl *fn_JoystickOpen)(int);
typedef void *           (__cdecl *fn_GameControllerGetJoystick)(void *);
typedef int32_t          (__cdecl *fn_JoystickInstanceID)(void *);
typedef const char *     (__cdecl *fn_NameForIndex)(int);
typedef int              (__cdecl *fn_TypeForIndex)(int);
typedef int32_t          (__cdecl *fn_GetDeviceInstanceID)(int);
typedef SDL_JoystickGUID (__cdecl *fn_GetDeviceGUID)(int);
typedef uint16_t         (__cdecl *fn_GetDeviceU16)(int);
typedef int              (__cdecl *fn_GetDeviceInt)(int);
typedef int              (__cdecl *fn_PollEvent)(SDL_Event *);
typedef int              (__cdecl *fn_WaitEvent)(SDL_Event *);
typedef int              (__cdecl *fn_WaitEventTimeout)(SDL_Event *, int);
typedef int              (__cdecl *fn_PeepEvents)(SDL_Event *, int, int, uint32_t, uint32_t);

#define LOAD_FN(h, type, name) ((type)(void *)GetProcAddress((h), (name)))

static HMODULE g_self = NULL;
static HMODULE g_real = NULL;
static volatile LONG g_inited = 0;
static int g_pad_index = -1;
static volatile LONG g_target_inst_id = -1;

static fn_NumJoysticks              p_NumJoysticks;
static fn_IsGameController          p_IsGameController;
static fn_GameControllerOpen        p_GameControllerOpen;
static fn_JoystickOpen              p_JoystickOpen;
static fn_GameControllerGetJoystick p_GameControllerGetJoystick;
static fn_JoystickInstanceID        p_JoystickInstanceID;
static fn_NameForIndex              p_JoystickNameForIndex;
static fn_NameForIndex              p_GameControllerNameForIndex;
static fn_TypeForIndex              p_GameControllerTypeForIndex;
static fn_NameForIndex              p_JoystickPathForIndex;
static fn_NameForIndex              p_GameControllerPathForIndex;
static fn_GetDeviceInstanceID       p_JoystickGetDeviceInstanceID;
static fn_GetDeviceGUID             p_JoystickGetDeviceGUID;
static fn_GetDeviceU16              p_JoystickGetDeviceVendor;
static fn_GetDeviceU16              p_JoystickGetDeviceProduct;
static fn_GetDeviceU16              p_JoystickGetDeviceProductVersion;
static fn_GetDeviceInt              p_JoystickGetDeviceType;
static fn_GetDeviceInt              p_JoystickGetDevicePlayerIndex;
static fn_PollEvent                 p_PollEvent;
static fn_WaitEvent                 p_WaitEvent;
static fn_WaitEventTimeout          p_WaitEventTimeout;
static fn_PeepEvents                p_PeepEvents;

static void parse_pad_index(void) {
    char buf[32];
    DWORD n = GetEnvironmentVariableA("LPM_PAD_INDEX", buf, sizeof(buf));
    if (n == 0 || n >= sizeof(buf)) {
        g_pad_index = -1;
        return;
    }
    char *end = NULL;
    long v = strtol(buf, &end, 10);
    if (end == buf || *end != '\0' || v < 0 || v > 31) {
        g_pad_index = -1;
        return;
    }
    g_pad_index = (int)v;
}

static void ensure_init(void) {
    if (InterlockedCompareExchange(&g_inited, 0, 0) == 2) {
        return;
    }
    if (InterlockedCompareExchange(&g_inited, 1, 0) == 0) {
        parse_pad_index();

        char path[MAX_PATH];
        HMODULE h = NULL;
        if (g_self && GetModuleFileNameA(g_self, path, MAX_PATH) > 0) {
            char *slash = strrchr(path, '\\');
            if (slash) {
                *(slash + 1) = '\0';
                if (strlen(path) + strlen("SDL2_real.dll") + 1 < MAX_PATH) {
                    strcat(path, "SDL2_real.dll");
                    h = LoadLibraryA(path);
                }
            }
        }
        if (!h) {
            h = LoadLibraryA("SDL2_real.dll");
        }
        g_real = h;
        if (h) {
            p_NumJoysticks                    = LOAD_FN(h, fn_NumJoysticks, "SDL_NumJoysticks");
            p_IsGameController                = LOAD_FN(h, fn_IsGameController, "SDL_IsGameController");
            p_GameControllerOpen              = LOAD_FN(h, fn_GameControllerOpen, "SDL_GameControllerOpen");
            p_JoystickOpen                    = LOAD_FN(h, fn_JoystickOpen, "SDL_JoystickOpen");
            p_GameControllerGetJoystick       = LOAD_FN(h, fn_GameControllerGetJoystick, "SDL_GameControllerGetJoystick");
            p_JoystickInstanceID              = LOAD_FN(h, fn_JoystickInstanceID, "SDL_JoystickInstanceID");
            p_JoystickNameForIndex            = LOAD_FN(h, fn_NameForIndex, "SDL_JoystickNameForIndex");
            p_GameControllerNameForIndex      = LOAD_FN(h, fn_NameForIndex, "SDL_GameControllerNameForIndex");
            p_GameControllerTypeForIndex      = LOAD_FN(h, fn_TypeForIndex, "SDL_GameControllerTypeForIndex");
            p_JoystickPathForIndex            = LOAD_FN(h, fn_NameForIndex, "SDL_JoystickPathForIndex");
            p_GameControllerPathForIndex      = LOAD_FN(h, fn_NameForIndex, "SDL_GameControllerPathForIndex");
            p_JoystickGetDeviceInstanceID     = LOAD_FN(h, fn_GetDeviceInstanceID, "SDL_JoystickGetDeviceInstanceID");
            p_JoystickGetDeviceGUID           = LOAD_FN(h, fn_GetDeviceGUID, "SDL_JoystickGetDeviceGUID");
            p_JoystickGetDeviceVendor         = LOAD_FN(h, fn_GetDeviceU16, "SDL_JoystickGetDeviceVendor");
            p_JoystickGetDeviceProduct        = LOAD_FN(h, fn_GetDeviceU16, "SDL_JoystickGetDeviceProduct");
            p_JoystickGetDeviceProductVersion = LOAD_FN(h, fn_GetDeviceU16, "SDL_JoystickGetDeviceProductVersion");
            p_JoystickGetDeviceType           = LOAD_FN(h, fn_GetDeviceInt, "SDL_JoystickGetDeviceType");
            p_JoystickGetDevicePlayerIndex    = LOAD_FN(h, fn_GetDeviceInt, "SDL_JoystickGetDevicePlayerIndex");
            p_PollEvent                       = LOAD_FN(h, fn_PollEvent, "SDL_PollEvent");
            p_WaitEvent                       = LOAD_FN(h, fn_WaitEvent, "SDL_WaitEvent");
            p_WaitEventTimeout                = LOAD_FN(h, fn_WaitEventTimeout, "SDL_WaitEventTimeout");
            p_PeepEvents                      = LOAD_FN(h, fn_PeepEvents, "SDL_PeepEvents");
        }
        InterlockedExchange(&g_inited, 2);
    } else {
        while (InterlockedCompareExchange(&g_inited, 0, 0) != 2) {
            Sleep(0);
        }
    }
}

static int32_t target_instance_id(void) {
    LONG id = InterlockedCompareExchange(&g_target_inst_id, 0, 0);
    if (id >= 0) {
        return (int32_t)id;
    }
    if (g_pad_index >= 0 && p_JoystickGetDeviceInstanceID) {
        int32_t dev_id = p_JoystickGetDeviceInstanceID(g_pad_index);
        if (dev_id >= 0) {
            InterlockedExchange(&g_target_inst_id, (LONG)dev_id);
            return dev_id;
        }
    }
    return -1;
}

static int is_joy_or_pad_event(uint32_t t) {
    return (t >= SDL_JOYAXISMOTION && t <= SDL_JOYBATTERYUPDATED) ||
           (t >= SDL_CONTROLLERAXISMOTION && t <= SDL_CONTROLLERSENSORUPDATE);
}

static int allow_event(SDL_Event *ev) {
    if (!ev || g_pad_index < 0) {
        return 1;
    }
    if (!is_joy_or_pad_event(ev->type)) {
        return 1;
    }
    /* For *DEVICEADDED, ev->which is the device_index (0..N-1). */
    if (ev->type == SDL_JOYDEVICEADDED || ev->type == SDL_CONTROLLERDEVICEADDED) {
        if (ev->which != g_pad_index) {
            return 0;
        }
        if (p_JoystickGetDeviceInstanceID) {
            int32_t dev_id = p_JoystickGetDeviceInstanceID(g_pad_index);
            if (dev_id >= 0) {
                InterlockedExchange(&g_target_inst_id, (LONG)dev_id);
            }
        }
        ev->which = 0;
        return 1;
    }
    /* All other joystick/controller events carry the SDL_JoystickID instance ID. */
    int32_t want = target_instance_id();
    if (want < 0 || ev->which != want) {
        return 0;
    }
    if (ev->type == SDL_JOYDEVICEREMOVED || ev->type == SDL_CONTROLLERDEVICEREMOVED) {
        InterlockedExchange(&g_target_inst_id, -1);
    }
    return 1;
}

BOOL WINAPI DllMain(HINSTANCE hinst, DWORD reason, LPVOID reserved) {
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH) {
        g_self = hinst;
        DisableThreadLibraryCalls(hinst);
    }
    return TRUE;
}

__declspec(dllexport) int __cdecl SDL_NumJoysticks(void) {
    ensure_init();
    if (!p_NumJoysticks) return 0;
    int n = p_NumJoysticks();
    if (g_pad_index < 0) return n;
    return (n > g_pad_index) ? 1 : 0;
}

__declspec(dllexport) int __cdecl SDL_IsGameController(int device_index) {
    ensure_init();
    if (!p_IsGameController) return 0;
    if (g_pad_index < 0) return p_IsGameController(device_index);
    if (device_index != 0) return 0;
    return p_IsGameController(g_pad_index);
}

__declspec(dllexport) void * __cdecl SDL_GameControllerOpen(int device_index) {
    ensure_init();
    if (!p_GameControllerOpen) return NULL;
    if (g_pad_index < 0) return p_GameControllerOpen(device_index);
    if (device_index != 0) return NULL;
    void *gc = p_GameControllerOpen(g_pad_index);
    if (gc && p_GameControllerGetJoystick && p_JoystickInstanceID) {
        void *joy = p_GameControllerGetJoystick(gc);
        if (joy) {
            int32_t id = p_JoystickInstanceID(joy);
            if (id >= 0) {
                InterlockedExchange(&g_target_inst_id, (LONG)id);
            }
        }
    }
    return gc;
}

__declspec(dllexport) void * __cdecl SDL_JoystickOpen(int device_index) {
    ensure_init();
    if (!p_JoystickOpen) return NULL;
    if (g_pad_index < 0) return p_JoystickOpen(device_index);
    if (device_index != 0) return NULL;
    void *joy = p_JoystickOpen(g_pad_index);
    if (joy && p_JoystickInstanceID) {
        int32_t id = p_JoystickInstanceID(joy);
        if (id >= 0) {
            InterlockedExchange(&g_target_inst_id, (LONG)id);
        }
    }
    return joy;
}

__declspec(dllexport) const char * __cdecl SDL_JoystickNameForIndex(int device_index) {
    ensure_init();
    if (!p_JoystickNameForIndex) return NULL;
    if (g_pad_index < 0) return p_JoystickNameForIndex(device_index);
    if (device_index != 0) return NULL;
    return p_JoystickNameForIndex(g_pad_index);
}

__declspec(dllexport) const char * __cdecl SDL_GameControllerNameForIndex(int device_index) {
    ensure_init();
    if (!p_GameControllerNameForIndex) return NULL;
    if (g_pad_index < 0) return p_GameControllerNameForIndex(device_index);
    if (device_index != 0) return NULL;
    return p_GameControllerNameForIndex(g_pad_index);
}

__declspec(dllexport) int __cdecl SDL_GameControllerTypeForIndex(int device_index) {
    ensure_init();
    if (!p_GameControllerTypeForIndex) return 0;
    if (g_pad_index < 0) return p_GameControllerTypeForIndex(device_index);
    if (device_index != 0) return 0;
    return p_GameControllerTypeForIndex(g_pad_index);
}

__declspec(dllexport) const char * __cdecl SDL_JoystickPathForIndex(int device_index) {
    ensure_init();
    if (!p_JoystickPathForIndex) return NULL;
    if (g_pad_index < 0) return p_JoystickPathForIndex(device_index);
    if (device_index != 0) return NULL;
    return p_JoystickPathForIndex(g_pad_index);
}

__declspec(dllexport) const char * __cdecl SDL_GameControllerPathForIndex(int device_index) {
    ensure_init();
    if (!p_GameControllerPathForIndex) return NULL;
    if (g_pad_index < 0) return p_GameControllerPathForIndex(device_index);
    if (device_index != 0) return NULL;
    return p_GameControllerPathForIndex(g_pad_index);
}

__declspec(dllexport) int32_t __cdecl SDL_JoystickGetDeviceInstanceID(int device_index) {
    ensure_init();
    if (!p_JoystickGetDeviceInstanceID) return -1;
    if (g_pad_index < 0) return p_JoystickGetDeviceInstanceID(device_index);
    if (device_index != 0) return -1;
    return p_JoystickGetDeviceInstanceID(g_pad_index);
}

__declspec(dllexport) SDL_JoystickGUID __cdecl SDL_JoystickGetDeviceGUID(int device_index) {
    ensure_init();
    SDL_JoystickGUID zero;
    memset(&zero, 0, sizeof(zero));
    if (!p_JoystickGetDeviceGUID) return zero;
    if (g_pad_index < 0) return p_JoystickGetDeviceGUID(device_index);
    if (device_index != 0) return zero;
    return p_JoystickGetDeviceGUID(g_pad_index);
}

__declspec(dllexport) uint16_t __cdecl SDL_JoystickGetDeviceVendor(int device_index) {
    ensure_init();
    if (!p_JoystickGetDeviceVendor) return 0;
    if (g_pad_index < 0) return p_JoystickGetDeviceVendor(device_index);
    if (device_index != 0) return 0;
    return p_JoystickGetDeviceVendor(g_pad_index);
}

__declspec(dllexport) uint16_t __cdecl SDL_JoystickGetDeviceProduct(int device_index) {
    ensure_init();
    if (!p_JoystickGetDeviceProduct) return 0;
    if (g_pad_index < 0) return p_JoystickGetDeviceProduct(device_index);
    if (device_index != 0) return 0;
    return p_JoystickGetDeviceProduct(g_pad_index);
}

__declspec(dllexport) uint16_t __cdecl SDL_JoystickGetDeviceProductVersion(int device_index) {
    ensure_init();
    if (!p_JoystickGetDeviceProductVersion) return 0;
    if (g_pad_index < 0) return p_JoystickGetDeviceProductVersion(device_index);
    if (device_index != 0) return 0;
    return p_JoystickGetDeviceProductVersion(g_pad_index);
}

__declspec(dllexport) int __cdecl SDL_JoystickGetDeviceType(int device_index) {
    ensure_init();
    if (!p_JoystickGetDeviceType) return 0;
    if (g_pad_index < 0) return p_JoystickGetDeviceType(device_index);
    if (device_index != 0) return 0;
    return p_JoystickGetDeviceType(g_pad_index);
}

__declspec(dllexport) int __cdecl SDL_JoystickGetDevicePlayerIndex(int device_index) {
    ensure_init();
    if (!p_JoystickGetDevicePlayerIndex) return -1;
    if (g_pad_index < 0) return p_JoystickGetDevicePlayerIndex(device_index);
    if (device_index != 0) return -1;
    return p_JoystickGetDevicePlayerIndex(g_pad_index);
}

__declspec(dllexport) int __cdecl SDL_PollEvent(SDL_Event *ev) {
    ensure_init();
    if (!p_PollEvent) return 0;
    if (g_pad_index < 0 || !ev) return p_PollEvent(ev);
    while (p_PollEvent(ev)) {
        if (allow_event(ev)) return 1;
    }
    return 0;
}

__declspec(dllexport) int __cdecl SDL_WaitEvent(SDL_Event *ev) {
    ensure_init();
    if (!p_WaitEvent) return 0;
    if (g_pad_index < 0 || !ev) return p_WaitEvent(ev);
    while (p_WaitEvent(ev)) {
        if (allow_event(ev)) return 1;
    }
    return 0;
}

__declspec(dllexport) int __cdecl SDL_WaitEventTimeout(SDL_Event *ev, int timeout) {
    ensure_init();
    if (!p_WaitEventTimeout) return 0;
    if (g_pad_index < 0 || !ev) return p_WaitEventTimeout(ev, timeout);
    DWORD start = GetTickCount();
    int rem = timeout;
    while (p_WaitEventTimeout(ev, rem)) {
        if (allow_event(ev)) return 1;
        if (timeout <= 0) return 0;
        DWORD elapsed = GetTickCount() - start;
        if ((int)elapsed >= timeout) return 0;
        rem = timeout - (int)elapsed;
    }
    return 0;
}

__declspec(dllexport) int __cdecl SDL_PeepEvents(SDL_Event *events, int numevents, int action, uint32_t minType, uint32_t maxType) {
    ensure_init();
    if (!p_PeepEvents) return -1;
    if (g_pad_index < 0 || !events || action == SDL_ADDEVENT) {
        return p_PeepEvents(events, numevents, action, minType, maxType);
    }
    int n = p_PeepEvents(events, numevents, action, minType, maxType);
    if (n <= 0) return n;
    int kept = 0;
    for (int i = 0; i < n; i++) {
        if (allow_event(&events[i])) {
            if (kept != i) {
                events[kept] = events[i];
            }
            kept++;
        }
    }
    return kept;
}
