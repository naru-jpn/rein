#!/usr/bin/env python3
"""Generate ReinAgent.xcodeproj with stable, name-based object IDs.

Update APP_SOURCES and TEST_SOURCES when files change, then run
make ios-project from the repository root. Do not edit project.pbxproj directly.
"""
import hashlib
import os

APP_SOURCES = ["HostApp.swift"]  # HostApp/
TEST_SOURCES = [
    "AgentTests.swift", "HTTPServer.swift", "Agent.swift", "Tree.swift", "Input.swift",
    "ReinEventSynthesizer.m", "ReinSnapshot.m",
]  # AgentUITests/
TEST_HEADERS = ["ReinEventSynthesizer.h", "ReinSnapshot.h", "ReinAgentUITests-Bridging-Header.h"]  # AgentUITests/
DEPLOYMENT_TARGET = "17.0"  # The UI tests target iOS 17 and later.

FILE_TYPES = {".swift": "sourcecode.swift", ".m": "sourcecode.c.objc", ".h": "sourcecode.c.h"}


def oid(name):
    return hashlib.md5(name.encode()).hexdigest()[:24].upper()


def file_type(name):
    return FILE_TYPES[os.path.splitext(name)[1]]


def generate():
    objs = []
    add = objs.append
    for f in APP_SOURCES + TEST_SOURCES + TEST_HEADERS:
        add(f'{oid("fr" + f)} = {{isa = PBXFileReference; lastKnownFileType = {file_type(f)}; path = "{f}"; sourceTree = "<group>"; }};')
    add(f'{oid("appprod")} = {{isa = PBXFileReference; explicitFileType = wrapper.application; includeInIndex = 0; path = ReinAgentHost.app; sourceTree = BUILT_PRODUCTS_DIR; }};')
    add(f'{oid("testprod")} = {{isa = PBXFileReference; explicitFileType = wrapper.cfbundle; includeInIndex = 0; path = ReinAgentUITests.xctest; sourceTree = BUILT_PRODUCTS_DIR; }};')
    for f in APP_SOURCES + TEST_SOURCES:
        add(f'{oid("bf" + f)} = {{isa = PBXBuildFile; fileRef = {oid("fr" + f)}; }};')

    def ids(prefix, names):
        return ", ".join(oid(prefix + n) for n in names)

    add(f'{oid("gmain")} = {{isa = PBXGroup; children = ({oid("ghost")}, {oid("gtests")}, {oid("gprod")}, ); sourceTree = "<group>"; }};')
    add(f'{oid("ghost")} = {{isa = PBXGroup; children = ({ids("fr", APP_SOURCES)}, ); path = HostApp; sourceTree = "<group>"; }};')
    add(f'{oid("gtests")} = {{isa = PBXGroup; children = ({ids("fr", TEST_SOURCES + TEST_HEADERS)}, ); path = AgentUITests; sourceTree = "<group>"; }};')
    add(f'{oid("gprod")} = {{isa = PBXGroup; children = ({oid("appprod")}, {oid("testprod")}, ); name = Products; sourceTree = "<group>"; }};')

    add(f'{oid("appsrc")} = {{isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = ({ids("bf", APP_SOURCES)}, ); runOnlyForDeploymentPostprocessing = 0; }};')
    add(f'{oid("testsrc")} = {{isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = ({ids("bf", TEST_SOURCES)}, ); runOnlyForDeploymentPostprocessing = 0; }};')
    for t in ["app", "test"]:
        add(f'{oid(t + "fw")} = {{isa = PBXFrameworksBuildPhase; buildActionMask = 2147483647; files = ( ); runOnlyForDeploymentPostprocessing = 0; }};')
        add(f'{oid(t + "res")} = {{isa = PBXResourcesBuildPhase; buildActionMask = 2147483647; files = ( ); runOnlyForDeploymentPostprocessing = 0; }};')

    add(f'{oid("apptarget")} = {{isa = PBXNativeTarget; buildConfigurationList = {oid("appcl")}; buildPhases = ({oid("appsrc")}, {oid("appfw")}, {oid("appres")}, ); buildRules = ( ); dependencies = ( ); name = ReinAgentHost; productName = ReinAgentHost; productReference = {oid("appprod")}; productType = "com.apple.product-type.application"; }};')
    add(f'{oid("testtarget")} = {{isa = PBXNativeTarget; buildConfigurationList = {oid("testcl")}; buildPhases = ({oid("testsrc")}, {oid("testfw")}, {oid("testres")}, ); buildRules = ( ); dependencies = ({oid("dep")}, ); name = ReinAgentUITests; productName = ReinAgentUITests; productReference = {oid("testprod")}; productType = "com.apple.product-type.bundle.ui-testing"; }};')
    add(f'{oid("dep")} = {{isa = PBXTargetDependency; target = {oid("apptarget")}; targetProxy = {oid("proxy")}; }};')
    add(f'{oid("proxy")} = {{isa = PBXContainerItemProxy; containerPortal = {oid("project")}; proxyType = 1; remoteGlobalIDString = {oid("apptarget")}; remoteInfo = ReinAgentHost; }};')
    add(f'{oid("project")} = {{isa = PBXProject; attributes = {{BuildIndependentTargetsInParallel = 1; LastSwiftUpdateCheck = 1600; LastUpgradeCheck = 1600; TargetAttributes = {{ {oid("testtarget")} = {{TestTargetID = {oid("apptarget")}; }}; }}; }}; buildConfigurationList = {oid("projcl")}; compatibilityVersion = "Xcode 14.0"; developmentRegion = en; hasScannedForEncodings = 0; knownRegions = (en, Base, ); mainGroup = {oid("gmain")}; productRefGroup = {oid("gprod")}; projectDirPath = ""; projectRoot = ""; targets = ({oid("apptarget")}, {oid("testtarget")}, ); }};')

    common = (f'ALWAYS_SEARCH_USER_PATHS = NO; CLANG_ENABLE_MODULES = YES; CLANG_ENABLE_OBJC_ARC = YES; CODE_SIGN_STYLE = Automatic; '
              f'IPHONEOS_DEPLOYMENT_TARGET = {DEPLOYMENT_TARGET}; SDKROOT = iphoneos; SUPPORTED_PLATFORMS = "iphoneos iphonesimulator"; '
              f'SWIFT_VERSION = 5.0; TARGETED_DEVICE_FAMILY = "1,2"; ENABLE_USER_SCRIPT_SANDBOXING = YES;')
    versions = 'MARKETING_VERSION = 0.10.0; CURRENT_PROJECT_VERSION = 10;'
    for cfg in ["Debug", "Release"]:
        extra = ('ONLY_ACTIVE_ARCH = YES; SWIFT_OPTIMIZATION_LEVEL = "-Onone"; DEBUG_INFORMATION_FORMAT = dwarf;' if cfg == "Debug"
                 else 'SWIFT_COMPILATION_MODE = wholemodule; DEBUG_INFORMATION_FORMAT = "dwarf-with-dsym";')
        add(f'{oid("proj" + cfg)} = {{isa = XCBuildConfiguration; buildSettings = {{ {common} {extra} }}; name = {cfg}; }};')
        add(f'{oid("app" + cfg)} = {{isa = XCBuildConfiguration; buildSettings = {{ GENERATE_INFOPLIST_FILE = YES; '
            f'INFOPLIST_FILE = HostApp/Info.plist; INFOPLIST_KEY_UILaunchScreen_Generation = YES; INFOPLIST_KEY_CFBundleDisplayName = "rein agent"; '
            f'INFOPLIST_KEY_NSMicrophoneUsageDescription = "This test app requests microphone access to verify system permission dialogs."; '
            f'INFOPLIST_KEY_UISupportedInterfaceOrientations = "UIInterfaceOrientationPortrait UIInterfaceOrientationLandscapeLeft UIInterfaceOrientationLandscapeRight"; '
            f'PRODUCT_BUNDLE_IDENTIFIER = "$(REIN_BUNDLE_PREFIX).host"; REIN_BUNDLE_PREFIX = io.rein.agent; '
            f'PRODUCT_NAME = "$(TARGET_NAME)"; {versions} LD_RUNPATH_SEARCH_PATHS = ("$(inherited)", "@executable_path/Frameworks", ); }}; name = {cfg}; }};')
        add(f'{oid("test" + cfg)} = {{isa = XCBuildConfiguration; buildSettings = {{ GENERATE_INFOPLIST_FILE = YES; '
            f'PRODUCT_BUNDLE_IDENTIFIER = "$(REIN_BUNDLE_PREFIX).runner"; REIN_BUNDLE_PREFIX = io.rein.agent; '
            f'PRODUCT_NAME = "$(TARGET_NAME)"; TEST_TARGET_NAME = ReinAgentHost; {versions} '
            f'SWIFT_OBJC_BRIDGING_HEADER = "AgentUITests/ReinAgentUITests-Bridging-Header.h"; '
            f'LD_RUNPATH_SEARCH_PATHS = ("$(inherited)", "@executable_path/Frameworks", "@loader_path/Frameworks", ); }}; name = {cfg}; }};')
    for name, prefix in [("projcl", "proj"), ("appcl", "app"), ("testcl", "test")]:
        add(f'{oid(name)} = {{isa = XCConfigurationList; buildConfigurations = ({oid(prefix + "Debug")}, {oid(prefix + "Release")}, ); defaultConfigurationIsVisible = 0; defaultConfigurationName = Release; }};')

    body = "".join("\t\t" + o + "\n" for o in objs)
    pbxproj = ("// !$*UTF8*$!\n{\n\tarchiveVersion = 1;\n\tclasses = {\n\t};\n\tobjectVersion = 56;\n\tobjects = {\n"
               + body + "\t};\n\trootObject = " + oid("project") + ";\n}\n")

    scheme = f'''<?xml version="1.0" encoding="UTF-8"?>
<Scheme LastUpgradeVersion = "1600" version = "1.7">
   <BuildAction parallelizeBuildables = "YES" buildImplicitDependencies = "YES">
      <BuildActionEntries>
         <BuildActionEntry buildForTesting = "YES" buildForRunning = "YES" buildForProfiling = "NO" buildForArchiving = "NO" buildForAnalyzing = "NO">
            <BuildableReference BuildableIdentifier = "primary" BlueprintIdentifier = "{oid("apptarget")}" BuildableName = "ReinAgentHost.app" BlueprintName = "ReinAgentHost" ReferencedContainer = "container:ReinAgent.xcodeproj"></BuildableReference>
         </BuildActionEntry>
      </BuildActionEntries>
   </BuildAction>
   <TestAction buildConfiguration = "Debug" selectedDebuggerIdentifier = "" selectedLauncherIdentifier = "Xcode.DebuggerFoundation.Launcher.LLDB" shouldUseLaunchSchemeArgsEnv = "YES">
      <Testables>
         <TestableReference skipped = "NO">
            <BuildableReference BuildableIdentifier = "primary" BlueprintIdentifier = "{oid("testtarget")}" BuildableName = "ReinAgentUITests.xctest" BlueprintName = "ReinAgentUITests" ReferencedContainer = "container:ReinAgent.xcodeproj"></BuildableReference>
         </TestableReference>
      </Testables>
   </TestAction>
   <LaunchAction buildConfiguration = "Debug" launchStyle = "0" useCustomWorkingDirectory = "NO" ignoresPersistentStateOnLaunch = "NO" debugDocumentVersioning = "YES" allowLocationSimulation = "YES">
   </LaunchAction>
</Scheme>
'''
    root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
    proj = os.path.join(root, "ReinAgent.xcodeproj")
    os.makedirs(os.path.join(proj, "xcshareddata", "xcschemes"), exist_ok=True)
    with open(os.path.join(proj, "project.pbxproj"), "w") as f:
        f.write(pbxproj)
    with open(os.path.join(proj, "xcshareddata", "xcschemes", "ReinAgent.xcscheme"), "w") as f:
        f.write(scheme)
    print("generated", proj)


if __name__ == "__main__":
    generate()
