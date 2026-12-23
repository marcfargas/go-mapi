#include "fs_utils.h"
#include <shlobj.h>
#include <cwctype>

namespace go_mapi {
namespace {
struct ScopedHandle {
    HANDLE value{INVALID_HANDLE_VALUE};
    explicit ScopedHandle(HANDLE handle = INVALID_HANDLE_VALUE) : value(handle) {}
    ~ScopedHandle() { if (value != INVALID_HANDLE_VALUE && value != nullptr) CloseHandle(value); }
    ScopedHandle(const ScopedHandle&) = delete;
    ScopedHandle& operator=(const ScopedHandle&) = delete;
};

constexpr wchar_t kSingletonMutexName[] = L"Local\\go-mapi-singleton-v3";

std::wstring KnownFolder(REFKNOWNFOLDERID folder) {
    PWSTR raw = nullptr;
    if (FAILED(SHGetKnownFolderPath(folder, 0, nullptr, &raw)) || !raw) return L"";
    std::wstring path(raw);
    CoTaskMemFree(raw);
    return path;
}

bool IsSafeAbsoluteDir(const std::wstring& path) {
    if (path.size() < 3 || !std::iswalpha(path[0]) || path[1] != L':' ||
        path[2] != L'\\' || path.find(L'\0') != std::wstring::npos ||
        path.find(L"\\..\\") != std::wstring::npos ||
        path.find(L"\\.\\") != std::wstring::npos) {
        return false;
    }
    return true;
}

std::wstring ReadInstallDirFromRegistry() {
    HKEY key = nullptr;
    if (RegOpenKeyExW(HKEY_LOCAL_MACHINE, L"SOFTWARE\\go-mapi", 0,
                      KEY_QUERY_VALUE | KEY_WOW64_64KEY, &key) != ERROR_SUCCESS) {
        return L"";
    }
    wchar_t value[MAX_PATH]{};
    DWORD type = 0, bytes = sizeof(value);
    const bool ok = RegQueryValueExW(key, L"InstallDir", nullptr, &type,
                                     reinterpret_cast<BYTE*>(value), &bytes) == ERROR_SUCCESS;
    RegCloseKey(key);
    if (!ok || type != REG_SZ || bytes < 4 * sizeof(wchar_t) ||
        bytes > sizeof(value) || bytes % sizeof(wchar_t) != 0) {
        return L"";
    }
    std::wstring dir(value, (bytes / sizeof(wchar_t)) - 1);
    while (!dir.empty() && (dir.back() == L'\0' || dir.back() == L'\\')) {
        dir.pop_back();
    }
    return IsSafeAbsoluteDir(dir) ? dir : L"";
}

// FOLDERID_ProgramFilesX64 fails for a WOW64 caller; read native ProgramFilesDir
// from the 64-bit HKLM view instead.
std::wstring NativeProgramFiles() {
    if (sizeof(void*) == 8) return KnownFolder(FOLDERID_ProgramFilesX64);
    HKEY key = nullptr;
    if (RegOpenKeyExW(HKEY_LOCAL_MACHINE,
                      L"SOFTWARE\\Microsoft\\Windows\\CurrentVersion", 0,
                      KEY_QUERY_VALUE | KEY_WOW64_64KEY, &key) != ERROR_SUCCESS) {
        return L"";
    }
    wchar_t value[MAX_PATH]{};
    DWORD type = 0, bytes = sizeof(value);
    const bool found = RegQueryValueExW(key, L"ProgramFilesDir", nullptr, &type,
                                        reinterpret_cast<BYTE*>(value), &bytes) == ERROR_SUCCESS;
    RegCloseKey(key);
    if (!found || type != REG_SZ || bytes < 4 * sizeof(wchar_t) ||
        bytes > sizeof(value) || bytes % sizeof(wchar_t) != 0) {
        return L"";
    }
    std::wstring path(value, (bytes / sizeof(wchar_t)) - 1);
    while (!path.empty() && (path.back() == L'\0' || path.back() == L'\\')) {
        path.pop_back();
    }
    return IsSafeAbsoluteDir(path) ? path : L"";
}

bool IsRegularFile(const std::wstring& path) {
    const DWORD attrs = GetFileAttributesW(path.c_str());
    return attrs != INVALID_FILE_ATTRIBUTES &&
           !(attrs & (FILE_ATTRIBUTE_DIRECTORY | FILE_ATTRIBUTE_REPARSE_POINT));
}
} // namespace

// Start the installed go-mapi.exe in the caller's session.
bool FsUtils::LaunchInstalledApp(const std::wstring& arguments) {
    std::wstring installDir = ReadInstallDirFromRegistry();
    if (installDir.empty()) {
        const std::wstring pf = NativeProgramFiles();
        if (pf.empty()) return false;
        installDir = pf + L"\\go-mapi";
    }

    const std::wstring exe = installDir + L"\\go-mapi.exe";
    if (!IsRegularFile(exe)) return false;

    std::wstring command = L"\"" + exe + L"\" " + arguments;
    STARTUPINFOW startup{};
    startup.cb = sizeof(startup);
    startup.dwFlags = STARTF_USESHOWWINDOW;
    startup.wShowWindow = SW_HIDE;
    PROCESS_INFORMATION process{};
    if (!CreateProcessW(exe.c_str(), command.data(), nullptr, nullptr, FALSE,
                        0, nullptr, installDir.c_str(), &startup, &process)) {
        return false;
    }
    ScopedHandle child(process.hProcess), thread(process.hThread);
    return true;
}

// Auto-launch the installed go-mapi tray app in the caller's interactive session
// when a MAPI call queues a message and the app is not already running.
// Covers silent winget/Store installs and post-install usage without requiring reboot.
bool FsUtils::ActivateSuiteAppAfterPublication() {
    // Fast path: app is already running in this session.
    ScopedHandle existing(OpenMutexW(SYNCHRONIZE, FALSE, kSingletonMutexName));
    if (existing.value != nullptr && existing.value != INVALID_HANDLE_VALUE) {
        return true;
    }

    return LaunchInstalledApp(L"--startup");
}
} // namespace go_mapi
