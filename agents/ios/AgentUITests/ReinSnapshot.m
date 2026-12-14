#import "ReinSnapshot.h"
#import <objc/message.h>

static NSString *const kErrorDomain = @"io.rein.agent";

/// Request only attributes consumed by the hierarchy builder.
/// Exclude unused attributes such as windowContextID.
static NSArray<NSString *> *KeyPaths(void) {
    return @[@"elementType", @"identifier", @"label", @"value", @"title", @"placeholderValue",
             @"frame", @"enabled", @"selected", @"hasFocus"];
}

static NSError *Failure(NSString *message) {
    return [NSError errorWithDomain:kErrorDomain code:1 userInfo:@{NSLocalizedDescriptionKey: message}];
}

@implementation ReinSnapshot

/// Resolve the accessibility client used by XCTest.
+ (nullable id)client {
    SEL sel = NSSelectorFromString(@"accessibilityInterface");
    XCUIDevice *device = XCUIDevice.sharedDevice;
    return [device respondsToSelector:sel] ? ((id (*)(id, SEL))objc_msgSend)(device, sel) : nil;
}

+ (BOOL)isAvailable {
    id client = [self client];
    return client &&
           [client respondsToSelector:NSSelectorFromString(@"requestSnapshotForElement:attributes:parameters:error:")] &&
           [client respondsToSelector:NSSelectorFromString(@"defaultParameters")] &&
           [NSClassFromString(@"XCElementSnapshot") respondsToSelector:NSSelectorFromString(@"axAttributesForElementSnapshotKeyPaths:isMacOS:")] &&
           [XCUIApplication instancesRespondToSelector:NSSelectorFromString(@"accessibilityElement")];
}

/// Map snapshot key paths to accessibility attribute identifiers.
+ (nullable NSArray *)attributes {
    static NSArray *attrs;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        id converted = ((id (*)(id, SEL, id, BOOL))objc_msgSend)(
            NSClassFromString(@"XCElementSnapshot"), NSSelectorFromString(@"axAttributesForElementSnapshotKeyPaths:isMacOS:"),
            [NSSet setWithArray:KeyPaths()], NO);
        attrs = [converted isKindOfClass:NSSet.class] ? [converted allObjects] : converted;
    });
    return attrs;
}

+ (nullable id<XCUIElementSnapshot>)snapshotOfApplication:(XCUIApplication *)app error:(NSError **)error {
    if (![self isAvailable]) {
        if (error) *error = Failure(@"private snapshot API is not available");
        return nil;
    }
    @try {
        id client = [self client];
        id params = ((id (*)(id, SEL))objc_msgSend)(client, NSSelectorFromString(@"defaultParameters"));
        id element = [app valueForKey:@"accessibilityElement"];
        NSArray *attrs = [self attributes];
        if (!element || !attrs) {
            if (error) *error = Failure(@"no accessibility element or attributes");
            return nil;
        }
        id result = ((id (*)(id, SEL, id, id, id, NSError **))objc_msgSend)(
            client, NSSelectorFromString(@"requestSnapshotForElement:attributes:parameters:error:"), element, attrs, params, error);
        // Verify that the result implements the expected snapshot interface.
        if ([result respondsToSelector:NSSelectorFromString(@"rootElementSnapshot")]) {
            result = ((id (*)(id, SEL))objc_msgSend)(result, NSSelectorFromString(@"rootElementSnapshot"));
        }
        if (![result conformsToProtocol:@protocol(XCUIElementSnapshot)]) {
            if (error && !*error) *error = Failure([NSString stringWithFormat:@"unexpected snapshot result %@", [result class]]);
            return nil;
        }
        return result;
    } @catch (NSException *e) {
        if (error) *error = Failure([NSString stringWithFormat:@"snapshot failed: %@", e.reason ?: e.name]);
        return nil;
    }
}

@end
