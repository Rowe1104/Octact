// A native SDK control for the application smoke test. No Go bindings,
// workbench, custom icon, global input or changes to the user's Shell.
#define UNICODE
#define _UNICODE
#include <windows.h>
#include <appmodel.h>
#include <shellapi.h>
#include <shlobj.h>
#include <stddef.h>
#include <stdio.h>
#pragma comment(lib, "advapi32.lib")

static_assert(sizeof(NOTIFYICONDATAW) == 976 && offsetof(NOTIFYICONDATAW, hIcon) == 32
              && offsetof(NOTIFYICONDATAW, uVersion) == 816, "unexpected Shell ABI");

// On a disposable hosted runner only. A session number alone does not
// identify the logon or the architecture of the process owning the taskbar.
// Do not print account names, identifiers, paths or package lists.
static bool logon(HANDLE process, LUID& id, int& elevated) {
    HANDLE token;
    if (!OpenProcessToken(process, TOKEN_QUERY, &token)) return false;
    TOKEN_STATISTICS stats{};
    TOKEN_ELEVATION elevation{};
    DWORD bytes;
    bool ok = GetTokenInformation(token, TokenStatistics, &stats, sizeof(stats), &bytes);
    if (ok) id = stats.AuthenticationId;
    if (GetTokenInformation(token, TokenElevation, &elevation, sizeof(elevation), &bytes))
        elevated = !!elevation.TokenIsElevated;
    CloseHandle(token);
    return ok;
}

static int registered(PCWSTR family) {
    UINT32 count = 0, length = 0;
    LONG status = GetPackagesByPackageFamily(family, &count, nullptr, &length, nullptr);
    if (status != ERROR_SUCCESS && status != ERROR_INSUFFICIENT_BUFFER) return -1;
    return count != 0;
}

// FindWindowEx only searches direct children. Cross-check it with a
// separate descendant walk. EnumChildWindows has no documented success
// return, so also require a known direct child as a positive witness.
struct Children {
    HWND taskbar, first, last, area;
    DWORD owner;
    bool sawFirst, sawLast, witnessed, unreadable;
    int matches;
};

static BOOL CALLBACK inspectChild(HWND h, LPARAM param) {
    auto& scan = *reinterpret_cast<Children*>(param);
    wchar_t name[256]{};
    DWORD pid = 0;
    int n = GetClassNameW(h, name, ARRAYSIZE(name));
    if (!n || n == ARRAYSIZE(name) - 1 || !GetWindowThreadProcessId(h, &pid) || !pid) {
        scan.unreadable = true;
        return TRUE;
    }
    if (h == scan.first) scan.sawFirst = true;
    if (h == scan.last) scan.sawLast = true;
    if (pid == scan.owner && GetAncestor(h, GA_PARENT) == scan.taskbar)
        scan.witnessed = true;
    if (!_wcsicmp(name, L"TrayNotifyWnd")) {
        scan.area = h;
        ++scan.matches;
    }
    return TRUE;
}

static void layout(HWND taskbar, DWORD owner) {
    RECT bar{}, rect{};
    bool barRect = taskbar && GetWindowRect(taskbar, &bar);
    SetLastError(ERROR_SUCCESS);
    HWND area = taskbar ? FindWindowExW(taskbar, nullptr, L"TrayNotifyWnd", nullptr) : nullptr;
    DWORD error = area ? 0 : GetLastError();
    Children scan{};
    scan.taskbar = taskbar;
    scan.owner = owner;
    if (taskbar) {
        scan.first = GetWindow(taskbar, GW_CHILD);
        if (scan.first) scan.last = GetWindow(scan.first, GW_HWNDLAST);
        EnumChildWindows(taskbar, inspectChild, reinterpret_cast<LPARAM>(&scan));
    }
    DWORD pid = 0;
    bool known = area && GetWindowThreadProcessId(area, &pid) && pid;
    bool measured = area && GetWindowRect(area, &rect);
    DWORD currentPID = 0;
    bool stable = taskbar && GetWindowThreadProcessId(taskbar, &currentPID) && currentPID == owner &&
        scan.sawFirst && scan.sawLast && GetWindow(taskbar, GW_CHILD) == scan.first &&
        GetWindow(scan.first, GW_HWNDLAST) == scan.last;
    printf("tray layout bar_rect=%d bar_width=%ld bar_height=%ld present=%d lookup_error=%lu "
           "scan_readable=%d witness=%d matches=%d agrees=%d owner=%d visible=%d rect=%d width=%ld height=%ld\n",
           barRect, barRect ? bar.right - bar.left : -1L, barRect ? bar.bottom - bar.top : -1L,
           !!area, error, scan.sawFirst && scan.sawLast && !scan.unreadable,
           stable && scan.witnessed, scan.matches, scan.area == area,
           known ? int(pid == owner && GetAncestor(area, GA_ROOT) == taskbar) : -1,
           area && IsWindow(area) ? !!IsWindowVisible(area) : -1, measured,
           measured ? rect.right - rect.left : -1L, measured ? rect.bottom - rect.top : -1L);
}

static void hostedContext(DWORD pid) {
    HANDLE shell = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pid);
    HANDLE self = GetCurrentProcess();
    USHORT app = 0, native = 0, explorer = 0, host = 0;
    // x64 emulation on Arm has no WOW64 layer. Keep raw WOW fields
    // distinct from the host and the executable PE checked by the driver.
    int wow = IsWow64Process2(self, &app, &native) ? app : -1;
    int shellWow = shell && IsWow64Process2(shell, &explorer, &host) ? explorer : -1;
    LUID a{}, b{};
    int appHigh = -1, shellHigh = -1, same = -1;
    if (logon(self, a, appHigh) && shell && logon(shell, b, shellHigh))
        same = a.LowPart == b.LowPart && a.HighPart == b.HighPart;
    wchar_t image[MAX_PATH]{}, expected[MAX_PATH]{};
    DWORD length = ARRAYSIZE(image);
    UINT dirLength = GetSystemWindowsDirectoryW(expected, ARRAYSIZE(expected));
    bool isExplorer = shell && dirLength && dirLength + 13 < ARRAYSIZE(expected) &&
        !wcscat_s(expected, L"\\explorer.exe") && QueryFullProcessImageNameW(shell, 0, image, &length)
        && !_wcsicmp(image, expected);
    if (shell) CloseHandle(shell);
    JOBOBJECT_BASIC_UI_RESTRICTIONS ui{};
    int limited = QueryInformationJobObject(nullptr, JobObjectBasicUIRestrictions, &ui, sizeof(ui), nullptr)
        ? static_cast<int>(ui.UIRestrictionsClass) : -1;
    printf("tray host native=%u wow=%d shell_host=%u shell_wow=%d same_logon=%d elevated=%d shell_elevated=%d job_ui=%d\n",
           native, wow, host, shellWow, same, appHigh, shellHigh, limited);
    USEROBJECTFLAGS flags{};
    DWORD needed;
    int interactive = GetUserObjectInformationW(GetProcessWindowStation(), UOI_FLAGS, &flags,
        sizeof(flags), &needed) ? !!(flags.dwFlags & WSF_VISIBLE) : -1;
    wchar_t path[MAX_PATH]{}, root[MAX_PATH]{};
    DWORD size = GetModuleFileNameW(nullptr, path, ARRAYSIZE(path));
    int drive = size && size < ARRAYSIZE(path) && GetVolumePathNameW(path, root, ARRAYSIZE(root))
        ? static_cast<int>(GetDriveTypeW(root)) : -1;
    printf("tray host interactive=%d drive_type=%d explorer=%d\n", interactive, drive, isExplorer);
    // KB5072911: registration is a prerequisite, not proof of a working XAML view.
    printf("tray host client_cbs=%d xaml_cbs=%d client_core=%d monitors=%d\n",
           registered(L"MicrosoftWindows.Client.CBS_cw5n1h2txyewy"),
           registered(L"Microsoft.UI.Xaml.CBS_8wekyb3d8bbwe"),
           registered(L"MicrosoftWindows.Client.Core_cw5n1h2txyewy"), GetSystemMetrics(SM_CMONITORS));
}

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

int main(int argc, char** argv) {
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
    printf("tray control shell=%d taskbar=%d visible=%d same_session=%d default_input=%d job=%d\n",
           !!shell, !!taskbar, !!IsWindowVisible(taskbar),
           same, visible, !!job);
    layout(taskbar, taskPID);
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
    HICON icon = LoadIconW(nullptr, IDI_APPLICATION); // shared system resource
    WNDCLASSW cls{};
    cls.lpfnWndProc = DefWindowProcW;
    cls.hInstance = GetModuleHandleW(nullptr);
    cls.hIcon = icon;
    cls.lpszClassName = L"Octact.SDKControl";
    HWND window = RegisterClassW(&cls) ? CreateWindowExW(0, cls.lpszClassName, L"Octact CI",
        WS_OVERLAPPEDWINDOW, 0, 0, 32, 32, nullptr, nullptr, cls.hInstance, nullptr) : nullptr;
    bool owned = window && GetWindowThreadProcessId(window, nullptr) == GetCurrentThreadId();
    printf("tray control sta=1 owned=%d stock_icon=%d size=%zu\n", owned, !!icon, sizeof(NOTIFYICONDATAW));
    bool ok = false, ready = false;
    MSG msg{};
    if (owned && PostMessageW(window, WM_APP + 2, 0, 0)) {
        while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
            if (msg.message == WM_QUIT) break;
            TranslateMessage(&msg);
            DispatchMessageW(&msg);
            if (msg.hwnd == window && msg.message == WM_APP + 2) {
                ready = true;
                break;
            }
        }
    }
    printf("tray control queue=%d\n", ready);
    if (owned && ready && icon && same && visible) {
        ok = probe(window, icon, false);
        // A GUID comparison is diagnostic only. Never turn a failure green.
        if (!ok) probe(window, icon, true);
    }
    if (window) DestroyWindow(window);
    UnregisterClassW(cls.lpszClassName, cls.hInstance);
    if (argc == 2 && !strcmp(argv[1], "--hosted") && same && taskPID == desktopPID)
        hostedContext(taskPID);
    CoUninitialize();
    return ok ? 0 : 3;
}
