#import <UIKit/UIKit.h>
@interface K26Renderer : NSObject
@property(nonatomic,copy,nullable) void (^onEvent)(NSString * _Nonnull, NSString * _Nonnull);
@property(nonatomic,readonly,nonnull) UIView *content;
- (void)bindKey:(NSString * _Nonnull)key;
- (void)updateCommand:(NSString * _Nonnull)seq command:(NSString * _Nonnull)command title:(NSString * _Nonnull)title lede:(NSString * _Nonnull)lede caption:(NSString * _Nonnull)caption chartFirst:(NSString * _Nonnull)chartFirst compact:(NSString * _Nonnull)compact baseVersion:(NSString * _Nonnull)baseVersion;
@end
