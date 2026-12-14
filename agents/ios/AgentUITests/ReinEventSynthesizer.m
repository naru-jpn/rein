#import "ReinEventSynthesizer.h"
#import <CoreGraphics/CoreGraphics.h>
#import <XCTest/XCTest.h>

// Declare only the selectors resolved at runtime.
// The names follow the private XCTest interfaces used by WebDriverAgent.
@interface NSObject (ReinXCTestPrivate)
- (id)initForTouchAtPoint:(CGPoint)point offset:(double)offset;
- (void)moveToPoint:(CGPoint)point atOffset:(double)offset;
- (void)liftUpAtOffset:(double)offset;
- (id)initWithName:(NSString *)name interfaceOrientation:(NSInteger)orientation;
- (void)addPointerEventPath:(id)path;
- (BOOL)synthesizeWithError:(NSError **)error;
- (id)eventSynthesizer;
- (void)synthesizeEvent:(id)event completion:(void (^)(BOOL success, NSError *error))completion;
@end

static NSString *const kErrorDomain = @"io.rein.agent";

@implementation ReinEventSynthesizer

+ (Class)recordClass { return NSClassFromString(@"XCSynthesizedEventRecord"); }
+ (Class)pathClass { return NSClassFromString(@"XCPointerEventPath"); }

/// Choose an available XCTest delivery mechanism.
/// Fall back to the event record where supported.
+ (id)deviceSynthesizer {
    XCUIDevice *device = XCUIDevice.sharedDevice;
    if (![device respondsToSelector:@selector(eventSynthesizer)]) return nil;
    id synth = [device eventSynthesizer];
    return [synth respondsToSelector:@selector(synthesizeEvent:completion:)] ? synth : nil;
}

+ (BOOL)isAvailable {
    Class rec = [self recordClass], path = [self pathClass];
    if (!rec || !path) return NO;
    BOOL recordOK = [rec instancesRespondToSelector:@selector(initWithName:interfaceOrientation:)] &&
                    [rec instancesRespondToSelector:@selector(addPointerEventPath:)];
    BOOL pathOK = [path instancesRespondToSelector:@selector(initForTouchAtPoint:offset:)] &&
                  [path instancesRespondToSelector:@selector(moveToPoint:atOffset:)] &&
                  [path instancesRespondToSelector:@selector(liftUpAtOffset:)];
    BOOL sendOK = [self deviceSynthesizer] != nil ||
                  [rec instancesRespondToSelector:@selector(synthesizeWithError:)];
    return recordOK && pathOK && sendOK;
}

+ (BOOL)synthesizePaths:(NSArray<NSArray<NSArray<NSNumber *> *> *> *)paths
            orientation:(NSInteger)orientation
                  error:(NSError **)error {
    if (![self isAvailable]) {
        if (error) *error = [NSError errorWithDomain:kErrorDomain code:1
                                            userInfo:@{NSLocalizedDescriptionKey: @"private event synthesis API is unavailable"}];
        return NO;
    }
    double end = 0;
    id record = [self recordForPaths:paths orientation:orientation end:&end];
    return [self send:record end:end error:error];
}

+ (id)recordForPaths:(NSArray<NSArray<NSArray<NSNumber *> *> *> *)paths orientation:(NSInteger)orientation end:(double *)end {
    id record = [[[self recordClass] alloc] initWithName:@"rein gesture" interfaceOrientation:orientation];
    for (NSArray<NSArray<NSNumber *> *> *points in paths) {
        NSArray<NSNumber *> *first = points.firstObject;
        id path = [[[self pathClass] alloc]
            initForTouchAtPoint:CGPointMake(first[0].doubleValue, first[1].doubleValue) offset:first[2].doubleValue];
        for (NSUInteger i = 1; i < points.count; i++) {
            NSArray<NSNumber *> *p = points[i], *prev = points[i - 1];
            if (p[0].doubleValue == prev[0].doubleValue && p[1].doubleValue == prev[1].doubleValue) continue; // Skip duplicate points.
            [path moveToPoint:CGPointMake(p[0].doubleValue, p[1].doubleValue) atOffset:p[2].doubleValue];
        }
        double lift = points.lastObject[2].doubleValue;
        [path liftUpAtOffset:lift];
        *end = MAX(*end, lift);
        [record addPointerEventPath:path];
    }
    return record;
}

+ (BOOL)send:(id)record end:(double)end error:(NSError **)error {
    id synth = [self deviceSynthesizer];
    if (!synth) return [record synthesizeWithError:error];

    // Pump the run loop while waiting for asynchronous completion.
    __block BOOL finished = NO, success = NO;
    __block NSError *failure = nil;
    [synth synthesizeEvent:record completion:^(BOOL ok, NSError *err) {
        success = ok;
        failure = err;
        finished = YES;
    }];
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:end + 30];
    while (!finished && [deadline timeIntervalSinceNow] > 0) {
        [[NSRunLoop currentRunLoop] runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
    }
    if (!finished) {
        if (error) *error = [NSError errorWithDomain:kErrorDomain code:2
                                            userInfo:@{NSLocalizedDescriptionKey: @"event synthesis timed out"}];
        return NO;
    }
    if (!success && error) {
        *error = failure ?: [NSError errorWithDomain:kErrorDomain code:3
                                            userInfo:@{NSLocalizedDescriptionKey: @"event synthesis failed"}];
    }
    return success;
}

@end
