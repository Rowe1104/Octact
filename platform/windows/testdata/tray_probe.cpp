// A native SDK control for the application smoke test. No Go bindings,
// workbench, custom icon, global input or changes to the user's Shell.
#define UNICODE
#define _UNICODE
#include <windows.h>
#include <shellapi.h>
#include <shlobj.h>
#include <stddef.h>
#include <stdio.h>

static_assert(sizeof(NOTIFYICONDATAW) == 976 && offsetof(NOTIFYICONDATAW, hIcon) == 32
              && offsetof(NOTIFYICONDATAW, uVersion) == 816, "unexpected Shell ABI");

static bool notify(DWORD op, NOTIFYICONDATAW& data, const char* stage) {
    SetLastError(ERROR_SUCCESS);
    const BOOL ok = Shell_NotifyIconW(op, &data);
    const DWORD hint = GetLastError(); // Only BOOL is authoritative.
    printf("tray control stage=%s ok=%d error_hint=%lu\n", stage, !!ok, ok ? 0UL : hint);
    return ok != FALSE;
}

static bool probe(HWND window, HICON icon, bool guid) {
    NOTIFYICONDATAW data{};
    data.cbSize = sizeof(data);
    data.hWnd = window;
    data.uID = 1;
    data.uFlags = NIF_ICON | NIF_MESSAGE;
    data.uCallbackMessage = WM_APP + 1;
    data.hIcon = icon;
    if (guid) {
        if (FAILED(CoCreateGuid(&data.guidItem))) return false;
        data.uFlags |= NIF_GUID;
    }
    printf("tray control identity=%s flags=%u\n", guid ? "guid" : "hwnd", data.uFlags);
    if (!notify(NIM_ADD, data, "add")) return false;
    data.uFlags = guid ? NIF_GUID : 0;
    data.uVersion = NOTIFYICON_VERSION_4;
    bool ok = notify(NIM_SETVERSION, data, "version");
    if (ok) {
        data.uFlags |= NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP;
        wcscpy_s(data.szTip, L"Octact CI");
        ok = notify(NIM_MODIFY, data, "modify");
    }
    return notify(NIM_DELETE, data, "delete") && ok;
}

int main() {
    setvbuf(stdout, nullptr, _IONBF, 0);
    if (FAILED(CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE))) return 2;
    HWND shell = GetShellWindow();
    HWND taskbar = FindWindowW(L"Shell_TrayWnd", nullptr);
    DWORD taskPID = 0, traySession = 0, session = 0;
    GetWindowThreadProcessId(taskbar, &taskPID);
    bool same = ProcessIdToSessionId(GetCurrentProcessId(), &session) && session &&
                ProcessIdToSessionId(taskPID, &traySession) && traySession == session;
    HDESK input = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    wchar_t name[64]{};
    DWORD size = 0;
    bool visible = input && GetUserObjectInformationW(input, UOI_NAME, name, sizeof(name), &size)
                   && !_wcsicmp(name, L"Default");
    if (input) CloseDesktop(input);
    BOOL job = FALSE;
    IsProcessInJob(GetCurrentProcess(), nullptr, &job);
    printf("tray control shell=%d taskbar=%d visible=%d notification_area=%d same_session=%d default_input=%d job=%d\n",
           !!shell, !!taskbar, !!IsWindowVisible(taskbar),
           taskbar && FindWindowExW(taskbar, nullptr, L"TrayNotifyWnd", nullptr), same, visible, !!job);
    // Read-only context for a hosted Shell. Notification state describes
    // interruption policy, not whether an icon was actually registered.
    QUERY_USER_NOTIFICATION_STATE state{};
    HRESULT query = SHQueryUserNotificationState(&state);
    DWORD desktopPID = 0;
    GetWindowThreadProcessId(shell, &desktopPID);
    printf("tray context shell_owns_taskbar=%d hung=%d remote_session=%d tray_hidden_policy=%d notification_state=%d\n",
           !!desktopPID && desktopPID == taskPID, taskbar && IsHungAppWindow(taskbar),
           !!GetSystemMetrics(SM_REMOTESESSION), !!SHRestricted(REST_NOTRAYITEMSDISPLAY),
           SUCCEEDED(query) ? static_cast<int>(state) : -1);
    HWND window = CreateWindowExW(0, L"STATIC", L"Octact CI", WS_POPUP, 0, 0, 0, 0,
                                  nullptr, nullptr, GetModuleHandleW(nullptr), nullptr);
    HICON icon = LoadIconW(nullptr, IDI_APPLICATION); // shared system resource
    bool owned = window && GetWindowThreadProcessId(window, nullptr) == GetCurrentThreadId();
    printf("tray control sta=1 owned=%d stock_icon=%d size=%zu\n", owned, !!icon, sizeof(NOTIFYICONDATAW));
    bool ok = false;
    if (owned && icon && same && visible) {
        ok = probe(window, icon, false);
        // A GUID comparison is diagnostic only. Never turn a failure green.
        if (!ok) probe(window, icon, true);
    }
    if (window) DestroyWindow(window);
    CoUninitialize();
    return ok ? 0 : 3;
}
