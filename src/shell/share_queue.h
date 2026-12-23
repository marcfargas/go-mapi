#pragma once

#include <stdexcept>
#include <string>
#include <vector>

#include <winrt/Windows.ApplicationModel.DataTransfer.h>

namespace go_mapi {

// The message is UTF-8 and written for the person who shared.
struct ShareError : std::runtime_error {
    using std::runtime_error::runtime_error;
};

// Queue one message from the content of a Windows share. Returns the path of
// the published descriptor. On failure nothing stays in the queue.
std::wstring PublishShare(const winrt::Windows::ApplicationModel::DataTransfer::DataPackageView& data);

// Queue one message with copies of the given files.
std::wstring PublishFiles(const std::vector<std::wstring>& paths);

} // namespace go_mapi
