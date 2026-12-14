#import <Foundation/Foundation.h>
#import <XCTest/XCTest.h>

NS_ASSUME_NONNULL_BEGIN

/// Request a focused set of attributes from XCAXClient_iOS.
/// Resolve the private API dynamically, as WebDriverAgent does.
///
/// This avoids some of the work in XCUIElement.snapshot(), including
/// target resolution and checks for system dialogs.
/// Only request attributes consumed by the hierarchy builder.
///
/// On failure, callers can fall back to the public API.
@interface ReinSnapshot : NSObject

/// Check for the required private classes and selectors.
+ (BOOL)isAvailable;

/// Return nil and set error if the snapshot is unavailable.
+ (nullable id<XCUIElementSnapshot>)snapshotOfApplication:(XCUIApplication *)app error:(NSError **)error;

@end

NS_ASSUME_NONNULL_END
