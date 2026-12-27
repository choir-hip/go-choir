#import <UIKit/UIKit.h>
@interface K26Renderer : NSObject
@property(nonatomic,copy,nullable) void (^onTotal)(NSString * _Nonnull);
@property(nonatomic,copy,nullable) void (^onStatus)(NSString * _Nonnull);
@property(nonatomic,readonly,nonnull) UIView *content;
- (void)bind:(NSString * _Nonnull)key tick:(NSString * _Nonnull)tick;
- (void)tickChanged:(NSString * _Nonnull)tick;
@end
