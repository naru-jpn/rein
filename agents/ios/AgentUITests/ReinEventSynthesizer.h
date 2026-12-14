#import <Foundation/Foundation.h>

NS_ASSUME_NONNULL_BEGIN

/// Synthesize multi-touch using XCSynthesizedEventRecord and XCPointerEventPath.
/// These private XCTest interfaces may change between Xcode versions.
/// Resolve classes dynamically to avoid linking private symbols.
@interface ReinEventSynthesizer : NSObject

/// Check for all required classes and selectors before use.
+ (BOOL)isAvailable;

/// Each path contains [x, y, t] samples for one finger.
/// Coordinates are screen points and time is in seconds from gesture start.
/// The call blocks until completion. Orientation uses UIInterfaceOrientation values.
+ (BOOL)synthesizePaths:(NSArray<NSArray<NSArray<NSNumber *> *> *> *)paths
            orientation:(NSInteger)orientation
                  error:(NSError **)error;

@end

NS_ASSUME_NONNULL_END
