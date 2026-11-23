// 由 install.sh 以 `swift platform/macos/register_input_source.swift <已安装的 .app 路径>` 运行：
// 向系统注册该输入法包，并启用其中可启用的输入源。只注册 / 启用，不切换当前输入法。
import Carbon
import Foundation

let bundleID = "com.hangewubi.inputmethod.HangeWubi"

guard CommandLine.arguments.count == 2 else {
    FileHandle.standardError.write("用法: register_input_source.swift <HangeWubi.app 路径>\n".data(using: .utf8)!)
    exit(2)
}
let appURL = URL(fileURLWithPath: CommandLine.arguments[1])

let status = TISRegisterInputSource(appURL as CFURL)
guard status == noErr else {
    FileHandle.standardError.write("TISRegisterInputSource 失败（OSStatus \(status)）\n".data(using: .utf8)!)
    exit(1)
}
print("  已注册输入源: \(appURL.path)")

let filter = [kTISPropertyBundleID as String: bundleID] as CFDictionary
let sources = (TISCreateInputSourceList(filter, true)?.takeRetainedValue() as? [TISInputSource]) ?? []
if sources.isEmpty {
    print("  系统暂未列出 \(bundleID) 的输入源（通常注销并重新登录后出现）")
}

func boolProperty(_ source: TISInputSource, _ key: CFString) -> Bool {
    guard let raw = TISGetInputSourceProperty(source, key) else { return false }
    return CFBooleanGetValue(Unmanaged<CFBoolean>.fromOpaque(raw).takeUnretainedValue())
}

func stringProperty(_ source: TISInputSource, _ key: CFString) -> String {
    guard let raw = TISGetInputSourceProperty(source, key) else { return "?" }
    return Unmanaged<CFString>.fromOpaque(raw).takeUnretainedValue() as String
}

var failed = false
for source in sources {
    let id = stringProperty(source, kTISPropertyInputSourceID)
    guard boolProperty(source, kTISPropertyInputSourceIsEnableCapable) else {
        print("  跳过（不可启用）: \(id)")
        continue
    }
    if boolProperty(source, kTISPropertyInputSourceIsEnabled) {
        print("  已启用: \(id)")
        continue
    }
    let err = TISEnableInputSource(source)
    if err == noErr {
        print("  启用: \(id)")
    } else {
        print("  启用失败（OSStatus \(err)）: \(id)")
        failed = true
    }
}
exit(failed ? 1 : 0)
