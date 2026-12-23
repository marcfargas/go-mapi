cmake_minimum_required(VERSION 3.19)

# Windows 11 integration: go-mapi-share.exe (Share target) and go-mapi-shell.dll
# (Explorer menu). Added by ../interceptor/CMakeLists.txt, whose queue producer
# sources and version it shares.

if(NOT CPPWINRT_INCLUDE_DIR)
    message(FATAL_ERROR "CPPWINRT_INCLUDE_DIR is not set; build with src/interceptor/build.ps1")
endif()

set(INTERCEPTOR_DIR "${CMAKE_CURRENT_SOURCE_DIR}/../interceptor")

file(READ "${CMAKE_CURRENT_SOURCE_DIR}/../installer/msix/identity.json" SHELL_IDENTITY)
string(JSON SHELL_PACKAGE GET "${SHELL_IDENTITY}" name)
string(JSON SHELL_PUBLISHER GET "${SHELL_IDENTITY}" publisher)
string(JSON SHELL_APPLICATION GET "${SHELL_IDENTITY}" applicationId)

function(shell_target target)
    target_compile_features(${target} PRIVATE cxx_std_20)
    target_include_directories(${target} PRIVATE "${INTERCEPTOR_DIR}" "${CMAKE_CURRENT_SOURCE_DIR}")
    target_include_directories(${target} SYSTEM PRIVATE "${CPPWINRT_INCLUDE_DIR}")
    target_compile_definitions(${target} PRIVATE GO_MAPI_VERSION="${GO_MAPI_VERSION}" UNICODE _UNICODE)
    target_compile_options(${target} PRIVATE -Wall -Wextra -Wno-unused-parameter)
    target_link_libraries(${target} PRIVATE ole32 oleaut32 runtimeobject shell32 shlwapi uuid advapi32 user32)
    target_link_options(${target} PRIVATE -static)
    set_target_properties(${target} PROPERTIES
        PREFIX ""
        RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/bin")
endfunction()

function(shell_resources target description filetype manifest_id)
    set(SHELL_BINARY "${target}")
    set(SHELL_DESCRIPTION "${description}")
    set(SHELL_FILETYPE "${filetype}")
    set(SHELL_MANIFEST_ID "${manifest_id}")
    set(SHELL_MANIFEST "${CMAKE_CURRENT_BINARY_DIR}/${target}.manifest")
    configure_file(app.manifest.in "${SHELL_MANIFEST}" @ONLY)
    configure_file(shell.rc.in "${CMAKE_CURRENT_BINARY_DIR}/${target}.rc" @ONLY)
    target_sources(${target} PRIVATE "${CMAKE_CURRENT_BINARY_DIR}/${target}.rc")
endfunction()

set(QUEUE_SOURCES
    share_queue.cpp
    "${INTERCEPTOR_DIR}/attachment_staging.cpp"
    "${INTERCEPTOR_DIR}/fs_utils.cpp"
    "${INTERCEPTOR_DIR}/json_writer.cpp"
)

add_executable(go-mapi-share WIN32 share_main.cpp ${QUEUE_SOURCES} "${INTERCEPTOR_DIR}/suite_activation.cpp")
shell_target(go-mapi-share)
target_link_options(go-mapi-share PRIVATE -municode)
shell_resources(go-mapi-share "go-mapi Share receiver" VFT_APP 1)

add_library(go-mapi-shell SHARED explorer_command.cpp explorer_command.def)
shell_target(go-mapi-shell)
shell_resources(go-mapi-shell "go-mapi Explorer command" VFT_DLL 2)

if(BUILD_TESTS)
    add_executable(share_queue_tests tests/share_queue_tests.cpp ${QUEUE_SOURCES})
    shell_target(share_queue_tests)
    target_include_directories(share_queue_tests PRIVATE "${INTERCEPTOR_DIR}/tests")
    add_test(NAME share_queue_tests COMMAND share_queue_tests)
endif()
