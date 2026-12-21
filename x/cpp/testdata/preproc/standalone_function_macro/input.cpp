#define PUSH_(n) _Pragma("push")
class A {
  PUSH_(4180)
  void f();
};
void g() {
  PUSH_(1);
}
void h() { PUSH_(2); }
