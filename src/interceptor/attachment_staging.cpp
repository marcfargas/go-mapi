#include "attachment_staging.h"
#include "fs_utils.h"
#include <windows.h>
#include <cctype>
#include <cstdint>
#include <unordered_set>
#include <vector>

namespace go_mapi {

bool CopyAttachmentsForStem(MailMessage& msg, const std::wstring& stem) {
    if (msg.attachments.empty()) return true;

    std::wstring attachDir = FsUtils::GetAttachmentsDirForStem(stem);
    if (attachDir.empty()) return false;
    if (!FsUtils::EnsureDirExists(attachDir)) {
        FsUtils::WriteErrorForStem(stem,
            "failed to create attachments directory");
        return false;
    }

    auto toLowerAscii = [](const std::string& s) {
        std::string lower = s;
        for (char& ch : lower) {
            ch = static_cast<char>(std::tolower(static_cast<unsigned char>(ch)));
        }
        return lower;
    };
    std::unordered_set<std::string> usedStageNames;
    std::vector<std::wstring> landed;  // for rollback on partial failure
    for (auto it = msg.attachments.begin(); it != msg.attachments.end();) {
        auto& att = *it;
        if (att.path.empty()) {
            // A descriptor without a source cannot be made queue-owned.
            // Omit it rather than publishing a message that the consumer must
            // reject after MAPISendMail has reported success.
            it = msg.attachments.erase(it);
            continue;
        }
        // Basename fallback: prefer explicit filename, else message_converter
        // already derived it from the path via FilenameFromPath.
        std::string basename = !att.filename.empty() ? att.filename : att.path;
        const size_t separator = basename.find_last_of("\\/");
        if (separator != std::string::npos) {
            basename = basename.substr(separator + 1);
        }
        if (basename.empty() || basename == "." || basename == "..") {
            FsUtils::RemoveAttachmentsDirForStem(stem);
            FsUtils::WriteErrorForStem(stem, "invalid attachment filename");
            return false;
        }

        // Disambiguate colliding basenames (case-insensitive on NTFS) on disk
        // while preserving the original display filename in att.filename.
        std::string stageName = basename;
        if (!usedStageNames.insert(toLowerAscii(stageName)).second) {
            const size_t dot = basename.find_last_of('.');
            const bool hasExt = (dot != std::string::npos && dot > 0);
            const std::string namePart = hasExt ? basename.substr(0, dot) : basename;
            const std::string extPart = hasExt ? basename.substr(dot) : "";
            for (int n = 2; n < 10000; ++n) {
                std::string candidate = namePart + " (" + std::to_string(n) + ")" + extPart;
                if (usedStageNames.insert(toLowerAscii(candidate)).second) {
                    stageName = std::move(candidate);
                    break;
                }
            }
        }

        std::wstring newPath;
        uint32_t newSize = 0;
        if (!FsUtils::CopyFileToDir(att.path, attachDir, stageName,
                                    newPath, newSize)) {
            // Roll back any files we already copied this message to keep the
            // queue clean — half-a-message would be worse than nothing.
            for (const auto& p : landed) {
                DeleteFileW(p.c_str());
            }
            RemoveDirectoryW(attachDir.c_str());
            FsUtils::WriteErrorForStem(stem,
                "failed to copy attachment to queue");
            return false;
        }
        landed.push_back(newPath);

        // Keep JSON descriptors complete even when MAPI supplied only a path.
        att.filename = basename;

        // Rewrite attachment path/size so the Gmail client reads from the
        // stable copy instead of the caller's about-to-be-deleted TEMP.
        int n = WideCharToMultiByte(CP_UTF8, 0, newPath.c_str(), -1,
                                    nullptr, 0, nullptr, nullptr);
        if (n <= 1) {
            FsUtils::RemoveAttachmentsDirForStem(stem);
            FsUtils::WriteErrorForStem(stem, "failed to encode queued attachment path");
            return false;
        }
        std::string newPathUtf8(static_cast<size_t>(n), '\0');
        if (WideCharToMultiByte(CP_UTF8, 0, newPath.c_str(), -1,
                                newPathUtf8.data(), n, nullptr, nullptr) != n) {
            FsUtils::RemoveAttachmentsDirForStem(stem);
            FsUtils::WriteErrorForStem(stem, "failed to encode queued attachment path");
            return false;
        }
        newPathUtf8.pop_back();
        att.path = newPathUtf8;
        att.size = newSize;
        ++it;
    }
    if (msg.attachments.empty()) {
        FsUtils::RemoveAttachmentsDirForStem(stem);
    }
    return true;
}

} // namespace go_mapi
