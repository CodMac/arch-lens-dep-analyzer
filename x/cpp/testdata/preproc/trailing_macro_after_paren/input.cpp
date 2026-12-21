#define PUGIXML_NOEXCEPT noexcept
PUGI__FN void f(int a) PUGIXML_NOEXCEPT
{
  g(a);
}
int h() PUGIXML_NOEXCEPT;
