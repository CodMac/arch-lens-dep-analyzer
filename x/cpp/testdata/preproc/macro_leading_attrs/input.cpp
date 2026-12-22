MY_ATTR const int g_x = 0;
MY_ATTR struct Foo { int a; };
MY_ATTR MyType g_v;
MY_ATTR MyType g_v2 = {};
MY_ATTR int g_a[3];
MY_ATTR static int g_s = 0;
MY_ATTR class Bar { int b; };
MY_ATTR enum E { A };
MY_ATTR union U2 { int c; float d; };
MY_ATTR typedef int myint;
MY_ATTR using myint2 = int;
MY_ATTR extern int g_e;
MY_ATTR template <class T> class Baz { T v; };
struct Q { MY_ATTR ~Q(); };
ULONG_PTR W::nextKey() { return 0; }
#define MYINT int
MYINT f();
