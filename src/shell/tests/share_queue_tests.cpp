#define DOCTEST_CONFIG_IMPLEMENT_WITH_MAIN
#include <windows.h>
#include "doctest.h"

#include "fs_utils.h"
#include "share_queue.h"

#include <filesystem>
#include <fstream>
#include <iterator>
#include <set>

#include <winrt/Windows.ApplicationModel.DataTransfer.h>
#include <winrt/Windows.Foundation.Collections.h>
#include <winrt/Windows.Storage.h>

namespace fs = std::filesystem;
using namespace winrt::Windows::ApplicationModel::DataTransfer;
using namespace winrt::Windows::Storage;

namespace {

std::string Read(const fs::path& path) {
    std::ifstream file(path, std::ios::binary);
    return {std::istreambuf_iterator<char>(file), {}};
}

bool Has(const std::string& text, const std::string& part) { return text.find(part) != std::string::npos; }

std::set<fs::path> QueueEntries() {
    std::set<fs::path> entries;
    for (const auto& entry : fs::directory_iterator(go_mapi::FsUtils::GetQueueDirectory())) entries.insert(entry.path());
    return entries;
}

struct Fixture {
    fs::path source = fs::temp_directory_path() / go_mapi::FsUtils::GenerateUniqueStem();
    std::wstring published;

    Fixture() {
        winrt::init_apartment();
        go_mapi::FsUtils::EnsureOutputDirectory();
        fs::create_directories(source / "other");
    }
    ~Fixture() {
        std::error_code ignored;
        fs::remove_all(source, ignored);
        if (!published.empty()) {
            fs::remove_all(fs::path(published).replace_extension(), ignored);
            fs::remove(published, ignored);
        }
        winrt::uninit_apartment();
    }
    fs::path Write(const fs::path& name, const std::string& content) {
        std::ofstream(source / name, std::ios::binary) << content;
        return source / name;
    }
    IStorageItem File(const fs::path& name, const std::string& content) {
        return StorageFile::GetFileFromPathAsync(Write(name, content).wstring()).get();
    }
};

} // namespace

TEST_CASE_FIXTURE(Fixture, "a shared link becomes the body, once") {
    DataPackage data;
    data.Properties().Title(L"Informe \"año\"");
    data.SetText(L"Look: https://example.com/a");
    data.SetWebLink(winrt::Windows::Foundation::Uri(L"https://example.com/a"));
    data.SetApplicationLink(winrt::Windows::Foundation::Uri(L"example-app:item"));
    published = go_mapi::PublishShare(data.GetView());

    const std::string json = Read(published);
    CHECK(Has(json, "\"version\":1,"));
    CHECK(Has(json, "\"interceptorVersion\":\"" GO_MAPI_VERSION "\""));
    CHECK(Has(json, "\"subject\":\"Informe \\\"a\xC3\xB1o\\\"\""));
    CHECK(Has(json, "\"body\":\"Look: https://example.com/a\\nexample-app:item\""));
    CHECK(Has(json, "\"bodyFormat\":\"plain\""));
    CHECK(Has(json, "\"attachments\":[]"));
    CHECK_FALSE(fs::exists(fs::path(published).replace_extension()));
}

TEST_CASE_FIXTURE(Fixture, "a link that only starts like another one is kept") {
    DataPackage data;
    data.SetText(L"https://example.com/abc");
    data.SetWebLink(winrt::Windows::Foundation::Uri(L"https://example.com/a"));
    published = go_mapi::PublishShare(data.GetView());
    CHECK(Has(Read(published), "\"body\":\"https://example.com/abc\\nhttps://example.com/a\""));
}

TEST_CASE_FIXTURE(Fixture, "shared files are copied beside the descriptor") {
    DataPackage data;
    data.SetStorageItems(winrt::single_threaded_vector<IStorageItem>(
        {File("a.txt", "first"), File(fs::path("other") / "a.txt", "second")}));
    published = go_mapi::PublishShare(data.GetView());

    const fs::path folder = fs::path(published).replace_extension();
    std::set<std::string> contents;
    for (const auto& entry : fs::directory_iterator(folder)) contents.insert(Read(entry.path()));
    CHECK(contents == std::set<std::string>{"first", "second"});

    const std::string json = Read(published);
    CHECK(Has(json, "\"filename\":\"a.txt\""));
    CHECK(Has(json, folder.filename().string() + "\\\\a.txt\",\"size\":5}"));
    CHECK(Has(json, "\"size\":6}"));
}

TEST_CASE_FIXTURE(Fixture, "a share that cannot be queued leaves nothing behind") {
    const auto before = QueueEntries();

    DataPackage folder;
    folder.SetStorageItems(winrt::single_threaded_vector<IStorageItem>(
        {File("a.txt", "first"), StorageFolder::GetFolderFromPathAsync((source / "other").wstring()).get()}));
    CHECK_THROWS_AS(go_mapi::PublishShare(folder.GetView()), go_mapi::ShareError);
    CHECK_THROWS_AS(go_mapi::PublishShare(DataPackage().GetView()), go_mapi::ShareError);
    CHECK_THROWS_AS(go_mapi::PublishFiles({}), go_mapi::ShareError);
    CHECK_THROWS_AS(go_mapi::PublishFiles({(source / "missing.txt").wstring()}), go_mapi::ShareError);

    CHECK(QueueEntries() == before);
}

TEST_CASE_FIXTURE(Fixture, "a read-only copy is removed when a later file fails") {
    const auto before = QueueEntries();
    const auto readOnly = Write("a.txt", "first");
    SetFileAttributesW(readOnly.c_str(), FILE_ATTRIBUTE_READONLY);
    CHECK_THROWS_AS(go_mapi::PublishFiles({readOnly.wstring(), (source / "missing.txt").wstring()}), go_mapi::ShareError);
    CHECK(QueueEntries() == before);
    SetFileAttributesW(readOnly.c_str(), FILE_ATTRIBUTE_NORMAL);
}

TEST_CASE_FIXTURE(Fixture, "files selected in Explorer become attachments") {
    published = go_mapi::PublishFiles({Write(L"\u00f1.txt", "first").wstring(), Write("b.txt", "second").wstring()});

    const std::string json = Read(published);
    CHECK(Has(json, "\"subject\":\"\xC3\xB1.txt (+1 more)\""));
    CHECK(Has(json, "\"bodyFormat\":\"plain\""));
    CHECK(Has(json, "\"filename\":\"\xC3\xB1.txt\""));
    CHECK(Has(json, "\"filename\":\"b.txt\""));
    CHECK(Read(fs::path(published).replace_extension() / "b.txt") == "second");
}

TEST_CASE_FIXTURE(Fixture, "one file selected in Explorer names the subject") {
    published = go_mapi::PublishFiles({Write(L"a\u00f1o 1.txt", "first").wstring()});
    CHECK(Has(Read(published), "\"subject\":\"a\xC3\xB1o 1.txt\""));
}
