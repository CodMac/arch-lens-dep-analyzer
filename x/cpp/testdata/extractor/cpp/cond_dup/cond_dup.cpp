// 条件编译两分支对同一方法各定义一次：类外定义共享 QN（不消歧），
// 两个定义条目都需保留，使两个分支的顶层语句各自产出动作关系；
// 但结构性关系（PARAMETER 等）按元素身份只产一份，不能随定义条目翻倍。
namespace cd {

struct Thing {
  int value_;
  void setup(int n);
};

#ifdef A
void Thing::setup(int n) {
  value_ = n;
  helper_a(value_);
}
#else
void Thing::setup(int n) {
  value_ = n;
  helper_b(value_);
}
#endif

}
