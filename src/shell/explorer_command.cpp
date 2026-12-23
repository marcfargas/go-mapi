// go-mapi-shell.dll: the "Email with go-mapi" entry in the Windows 11 Explorer
// menu. Windows hosts it in a COM surrogate of the go-mapi shell package, not
// in explorer.exe. It only hands the selected paths to go-mapi-share.exe, so
// Explorer never waits for file copies.
#include <windows.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <shobjidl.h>

#include <winrt/base.h>

#include <memory>
#include <string>
#include <vector>

namespace {

// Also in src/installer/msix/AppxManifest.xml.in.
constexpr GUID kCommandClsid{0xc18521cb, 0x32db, 0x49aa, {0xbd, 0xa5, 0xf3, 0xa3, 0x7b, 0xb0, 0x06, 0xb1}};

HMODULE moduleHandle = nullptr;

// The DLL is installed as <install folder>\shell\<version>\go-mapi-shell.dll.
std::wstring InstallFolder() {
    std::wstring path(32768, L'\0');
    path.resize(GetModuleFileNameW(moduleHandle, path.data(), static_cast<DWORD>(path.size())));
    for (int level = 0; level < 3; ++level) {
        const size_t separator = path.find_last_of(L'\\');
        if (separator == std::wstring::npos) winrt::throw_hresult(E_UNEXPECTED);
        path.resize(separator);
    }
    return path;
}

// Each path is followed by a NUL, the last one by two.
std::wstring SelectedPaths(IShellItemArray* selection) {
    std::wstring paths;
    DWORD count = 0;
    winrt::check_hresult(selection->GetCount(&count));
    for (DWORD index = 0; index < count; ++index) {
        winrt::com_ptr<IShellItem> item;
        winrt::check_hresult(selection->GetItemAt(index, item.put()));
        PWSTR path = nullptr;
        winrt::check_hresult(item->GetDisplayName(SIGDN_FILESYSPATH, &path));
        paths.append(path);
        CoTaskMemFree(path);
        paths.push_back(L'\0');
    }
    paths.push_back(L'\0');
    return paths;
}

void SendToReceiver(const std::wstring& paths) {
    winrt::handle readEnd, writeEnd;
    winrt::check_bool(CreatePipe(readEnd.put(), writeEnd.put(), nullptr, 0));
    winrt::check_bool(SetHandleInformation(readEnd.get(), HANDLE_FLAG_INHERIT, HANDLE_FLAG_INHERIT));

    // Pass only this pipe, not whatever else the surrogate has inheritable.
    SIZE_T size = 0;
    InitializeProcThreadAttributeList(nullptr, 1, 0, &size);
    std::vector<BYTE> storage(size);
    const auto attributes = reinterpret_cast<LPPROC_THREAD_ATTRIBUTE_LIST>(storage.data());
    winrt::check_bool(InitializeProcThreadAttributeList(attributes, 1, 0, &size));
    const std::unique_ptr<_PROC_THREAD_ATTRIBUTE_LIST, decltype(&DeleteProcThreadAttributeList)>
        attributeCleanup(attributes, &DeleteProcThreadAttributeList);
    HANDLE inherited = readEnd.get();
    winrt::check_bool(UpdateProcThreadAttribute(attributes, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
                                                &inherited, sizeof(inherited), nullptr, nullptr));

    const std::wstring folder = InstallFolder();
    const std::wstring exe = folder + L"\\go-mapi-share.exe";
    std::wstring command = L"\"" + exe + L"\" --files";
    STARTUPINFOEXW startup{};
    startup.StartupInfo.cb = sizeof(startup);
    startup.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
    startup.StartupInfo.hStdInput = inherited;
    startup.lpAttributeList = attributes;
    PROCESS_INFORMATION process{};
    winrt::check_bool(CreateProcessW(exe.c_str(), command.data(), nullptr, nullptr, TRUE,
                                     EXTENDED_STARTUPINFO_PRESENT, nullptr, folder.c_str(),
                                     &startup.StartupInfo, &process));
    CloseHandle(process.hThread);
    CloseHandle(process.hProcess);
    readEnd.close();

    const auto* data = reinterpret_cast<const BYTE*>(paths.data());
    size_t remaining = paths.size() * sizeof(wchar_t);
    while (remaining > 0) {
        DWORD written = 0;
        winrt::check_bool(WriteFile(writeEnd.get(), data, static_cast<DWORD>(remaining), &written, nullptr));
        data += written;
        remaining -= written;
    }
}

struct ExplorerCommand : winrt::implements<ExplorerCommand, IExplorerCommand> {
    IFACEMETHODIMP GetTitle(IShellItemArray*, PWSTR* title) override {
        return SHStrDupW(L"Email with go-mapi", title);
    }
    IFACEMETHODIMP GetIcon(IShellItemArray*, PWSTR* icon) override try {
        return SHStrDupW((InstallFolder() + L"\\go-mapi.exe,0").c_str(), icon);
    } catch (...) {
        return winrt::to_hresult();
    }
    IFACEMETHODIMP GetToolTip(IShellItemArray*, PWSTR* tip) override {
        *tip = nullptr;
        return E_NOTIMPL;
    }
    IFACEMETHODIMP GetCanonicalName(GUID* name) override {
        *name = kCommandClsid;
        return S_OK;
    }
    IFACEMETHODIMP GetState(IShellItemArray* selection, BOOL, EXPCMDSTATE* state) override {
        // Folders cannot be attached. Archives are both a folder and a stream.
        SFGAOF attributes = 0;
        const bool folder = selection &&
            SUCCEEDED(selection->GetAttributes(SIATTRIBFLAGS_AND, SFGAO_STREAM, &attributes)) &&
            !(attributes & SFGAO_STREAM);
        *state = folder ? ECS_HIDDEN : ECS_ENABLED;
        return S_OK;
    }
    IFACEMETHODIMP Invoke(IShellItemArray* selection, IBindCtx*) override try {
        if (!selection) return E_INVALIDARG;
        SendToReceiver(SelectedPaths(selection));
        return S_OK;
    } catch (...) {
        return winrt::to_hresult();
    }
    IFACEMETHODIMP GetFlags(EXPCMDFLAGS* flags) override {
        *flags = ECF_DEFAULT;
        return S_OK;
    }
    IFACEMETHODIMP EnumSubCommands(IEnumExplorerCommand** commands) override {
        *commands = nullptr;
        return E_NOTIMPL;
    }
};

struct ClassFactory : winrt::implements<ClassFactory, IClassFactory> {
    IFACEMETHODIMP CreateInstance(IUnknown* outer, REFIID iid, void** object) override try {
        *object = nullptr;
        if (outer) return CLASS_E_NOAGGREGATION;
        return winrt::make<ExplorerCommand>()->QueryInterface(iid, object);
    } catch (...) {
        return winrt::to_hresult();
    }
    IFACEMETHODIMP LockServer(BOOL lock) override {
        if (lock) ++winrt::get_module_lock();
        else --winrt::get_module_lock();
        return S_OK;
    }
};

} // namespace

BOOL WINAPI DllMain(HINSTANCE instance, DWORD reason, void*) {
    if (reason == DLL_PROCESS_ATTACH) {
        moduleHandle = instance;
        DisableThreadLibraryCalls(instance);
    }
    return TRUE;
}

STDAPI DllGetClassObject(REFCLSID clsid, REFIID iid, void** object) try {
    *object = nullptr;
    if (!IsEqualCLSID(clsid, kCommandClsid)) return CLASS_E_CLASSNOTAVAILABLE;
    return winrt::make<ClassFactory>()->QueryInterface(iid, object);
} catch (...) {
    return winrt::to_hresult();
}

STDAPI DllCanUnloadNow() {
    return winrt::get_module_lock() ? S_FALSE : S_OK;
}
