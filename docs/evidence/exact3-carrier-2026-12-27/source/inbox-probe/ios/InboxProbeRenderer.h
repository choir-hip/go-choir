#import <UIKit/UIKit.h>
@interface K26InboxRenderer : NSObject
@property(nonatomic,copy,nullable) void (^onEvent)(NSString * _Nonnull, NSString * _Nonnull);
@property(nonatomic,readonly,nonnull) UIView *content;
- (void)updateProps:(NSString * _Nonnull)layout draft:(NSString * _Nonnull)draft command:(NSString * _Nonnull)command seq:(NSString * _Nonnull)seq playing:(NSString * _Nonnull)playing;
@end
