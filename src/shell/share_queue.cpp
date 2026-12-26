#include <windows.h>

#include "share_queue.h"
#include "attachment_staging.h"
#include "fs_utils.h"
#include "json_writer.h"

#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Foundation.Collections.h>
#include <winrt/Windows.Storage.h>
#include <winrt/Windows.Storage.FileProperties.h>

#include <algorithm>
#include <cstdint>
#include <cstring>

namespace go_mapi {
namespace {

using namespace winrt::Windows::ApplicationModel::DataTransfer;
using namespace winrt::Windows::Storage;

// Owns queue\<stem>\ until the descriptor is published. The directory is
// created exclusively, so clean-up can only remove this message's files.
class PendingMessage {
public:
    PendingMessage() {
        if (!FsUtils::EnsureOutputDirectory()) throw ShareError("go-mapi could not open its queue folder.");
        for (int attempt = 0; attempt < 10; ++attempt) {
            stem_ = FsUtils::GenerateUniqueStem();
            if (CreateDirectoryW(directory().c_str(), nullptr)) return;
            if (GetLastError() != ERROR_ALREADY_EXISTS) break;
        }
        throw ShareError("go-mapi could not create a queue folder.");
    }
    ~PendingMessage() {
        if (!published_) FsUtils::RemoveAttachmentsDirForStem(stem_);
    }
    PendingMessage(const PendingMessage&) = delete;
    PendingMessage& operator=(const PendingMessage&) = delete;

    const std::wstring& stem() const { return stem_; }
    std::wstring directory() const { return FsUtils::GetAttachmentsDirForStem(stem_); }

    std::wstring Publish(const MailMessage& message) {
        const std::wstring path = JsonWriter::WriteMailToFileWithStem(message, stem_);
        if (path.empty()) throw ShareError("go-mapi could not write to its queue.");
        published_ = true;
        if (message.attachments.empty()) RemoveDirectoryW(directory().c_str());
        return path;
    }

private:
    std::wstring stem_;
    bool published_{false};
};

// True when the link stands on its own in the text, not as part of a longer one.
bool ContainsLink(const std::string& text, const std::string& link) {
    constexpr const char* kSpace = " \t\r\n";
    for (size_t at = text.find(link); at != std::string::npos; at = text.find(link, at + 1)) {
        const size_t end = at + link.size();
        const bool starts = at == 0 || std::strchr(kSpace, text[at - 1]);
        const bool ends = end == text.size() || std::strchr(kSpace, text[end]);
        if (starts && ends) return true;
    }
    return false;
}

void AppendLink(std::string& body, const winrt::Windows::Foundation::Uri& link) {
    if (!link) return;
    const std::string text = winrt::to_string(link.AbsoluteUri());
    if (text.empty() || ContainsLink(body, text)) return;
    if (!body.empty()) body += "\n";
    body += text;
}

// Copy through StorageFile: shared items may have no file system path.
Attachment CopyItem(const IStorageItem& item, const StorageFolder& target) {
    const auto file = item.try_as<StorageFile>();
    if (!file) throw ShareError("go-mapi can only attach files, not folders.");
    const auto copy = file.CopyAsync(target, file.Name(), NameCollisionOption::GenerateUniqueName).get();
    const uint64_t size = copy.GetBasicPropertiesAsync().get().Size();
    return {winrt::to_string(file.Name()), winrt::to_string(copy.Path()),
            static_cast<uint32_t>(std::min<uint64_t>(size, UINT32_MAX))};
}

// "a.txt" for one file, "a.txt (+2 more)" for three.
std::string SubjectFromAttachments(const std::vector<Attachment>& attachments) {
    if (attachments.empty()) return {};
    std::string subject = attachments.front().filename;
    if (attachments.size() > 1) subject += " (+" + std::to_string(attachments.size() - 1) + " more)";
    return subject;
}

} // namespace

std::wstring PublishShare(const DataPackageView& data) {
    MailMessage message;
    message.bodyFormat = "plain";
    message.originApp = "Windows Share";
    message.subject = winrt::to_string(data.Properties().Title());

    if (data.Contains(StandardDataFormats::Text())) {
        message.body = winrt::to_string(data.GetTextAsync().get());
    }
    if (data.Contains(StandardDataFormats::WebLink())) {
        AppendLink(message.body, data.GetWebLinkAsync().get());
    }
    if (data.Contains(StandardDataFormats::ApplicationLink())) {
        AppendLink(message.body, data.GetApplicationLinkAsync().get());
    }
    if (data.Contains(StandardDataFormats::Uri())) {
        AppendLink(message.body, data.GetUriAsync().get());
    }

    PendingMessage pending;
    if (data.Contains(StandardDataFormats::StorageItems())) {
        const auto items = data.GetStorageItemsAsync().get();
        const auto target = StorageFolder::GetFolderFromPathAsync(pending.directory()).get();
        for (const auto& item : items) {
            message.attachments.push_back(CopyItem(item, target));
        }
    }
    if (message.body.empty() && message.attachments.empty()) {
        throw ShareError("There is nothing in this share that go-mapi can email.");
    }
    return pending.Publish(message);
}

std::wstring PublishFiles(const std::vector<std::wstring>& paths) {
    if (paths.empty()) throw ShareError("No files were selected.");
    MailMessage message;
    message.bodyFormat = "plain";
    message.originApp = "explorer.exe";
    for (const auto& path : paths) {
        message.attachments.push_back({"", winrt::to_string(path), 0});
    }
    PendingMessage pending;
    if (!CopyAttachmentsForStem(message, pending.stem())) {
        throw ShareError("go-mapi could not copy the selected files.");
    }
    message.subject = SubjectFromAttachments(message.attachments);
    return pending.Publish(message);
}

} // namespace go_mapi
