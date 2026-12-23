// go-mapi-share.exe: turns a Windows share into a queued go-mapi message.
//
//   (share activation)  Windows starts it when the user picks go-mapi in Share.
//   --files             The Explorer command starts it and writes the selected
//                       paths to its standard input as UTF-16, each followed by
//                       a NUL, and one more NUL after the last.
#include <windows.h>

#include "fs_utils.h"
#include "share_queue.h"

#include <string>
#include <string_view>
#include <vector>

#include <winrt/Windows.ApplicationModel.h>
#include <winrt/Windows.ApplicationModel.Activation.h>
#include <winrt/Windows.ApplicationModel.DataTransfer.h>
#include <winrt/Windows.ApplicationModel.DataTransfer.ShareTarget.h>
#include <winrt/Windows.Foundation.h>

namespace {

using namespace winrt::Windows::ApplicationModel;

std::vector<std::wstring> ReadPathsFromStdin() {
    const HANDLE input = GetStdHandle(STD_INPUT_HANDLE);
    std::string bytes;
    char buffer[4096];
    DWORD read = 0;
    while (ReadFile(input, buffer, sizeof(buffer), &read, nullptr) && read > 0) bytes.append(buffer, read);
    std::wstring text(bytes.size() / sizeof(wchar_t), L'\0');
    memcpy(text.data(), bytes.data(), text.size() * sizeof(wchar_t));

    std::vector<std::wstring> paths;
    size_t start = 0;
    for (size_t end; (end = text.find(L'\0', start)) != std::wstring::npos; start = end + 1) {
        if (end == start) return paths;
        paths.push_back(text.substr(start, end - start));
    }
    // Without the end marker the selection was cut off. Do not queue part of it.
    throw go_mapi::ShareError("go-mapi did not receive the whole selection.");
}

// Publication is the commit point: once the message is queued the share has
// succeeded, even if go-mapi.exe cannot start now. It reads the queue later.
void StartApp() {
    (void)go_mapi::FsUtils::LaunchInstalledApp(L"");
}

int QueueSelectedFiles() {
    try {
        go_mapi::PublishFiles(ReadPathsFromStdin());
    } catch (const std::exception& error) {
        MessageBoxW(nullptr, winrt::to_hstring(error.what()).c_str(), L"go-mapi", MB_OK | MB_ICONERROR);
        return 1;
    }
    StartApp();
    return 0;
}

int ReceiveShare(const DataTransfer::ShareTarget::ShareOperation& operation) {
    winrt::hstring failure;
    try {
        operation.ReportStarted();
        go_mapi::PublishShare(operation.Data());
    } catch (const winrt::hresult_error& error) {
        failure = L"go-mapi could not read the shared content. " + error.message();
    } catch (const std::exception& error) {
        failure = winrt::to_hstring(error.what());
    }
    if (!failure.empty()) {
        operation.ReportError(failure);
        return 1;
    }
    StartApp();
    operation.ReportCompleted();
    return 0;
}

} // namespace

int WINAPI wWinMain(HINSTANCE, HINSTANCE, PWSTR commandLine, int) {
    try {
        winrt::init_apartment();
        if (std::wstring_view(commandLine) == L"--files") return QueueSelectedFiles();

        const auto activation = AppInstance::GetActivatedEventArgs();
        if (!activation || activation.Kind() != Activation::ActivationKind::ShareTarget) return 1;
        return ReceiveShare(activation.as<Activation::ShareTargetActivatedEventArgs>().ShareOperation());
    } catch (...) {
        return 1;
    }
}
