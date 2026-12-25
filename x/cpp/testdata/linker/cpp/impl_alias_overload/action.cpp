#include "action.h"

// 定义写全限定拼写，声明写短拼写：QN 不同但剥掉命名空间限定后一致。
// 两者 WithQN 展开后都变成 `task::delegate`，单靠展开签名会把 action/func
// 两个重载交叉误配。
void task::factory::continue_with(const task::action& a) { (void)a; }
void task::factory::continue_with(const task::func& f) { (void)f; }
void task::factory::on_about(const task::event_args& e) { (void)e; }
