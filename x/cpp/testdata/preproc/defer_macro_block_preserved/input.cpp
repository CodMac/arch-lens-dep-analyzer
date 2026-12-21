#define AUI_DEFER ARaiiHelper AUI_PP_CAT(x, __LINE__) = [&]
void f() {
  AUI_DEFER {
    g();
  };
}
