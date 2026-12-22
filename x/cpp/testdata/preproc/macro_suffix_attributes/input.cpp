struct S : B {
  void a() const MY_NOEXCEPT;
  void b() const & MY_ATTR;
  void c() noexcept(true) MY_ATTR { }
  void d() MY_NOEXCEPT override;
  void e() MY_NOEXCEPT MY_ATTR { g(); }
  void f() MY_ATTR = 0;
  S() MY_NOEXCEPT = default;
  void h() MY_ATTR = delete;
};
void i() MY_NOEXCEPT { g(); }
void j() __attribute__((noinline)) MY_ATTR { }
void k() [[deprecated]] MY_ATTR { }
