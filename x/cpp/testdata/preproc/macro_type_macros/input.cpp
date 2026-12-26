#define ret_of(T) decltype(T::value)
#define vec_of(T) std::vector<T>
#define TYPE_OF(x) typename x::type
#define LIST_HEAD(a,b) struct a
struct X { static int value; };
ret_of(X) f1();
vec_of(int) g_v;
TYPE_OF(Foo)::bar v;
LIST_HEAD(X,Y) &h;
LIST_HEAD(X,Y) const *p;
std::vector<vec_of(int)> tv;
using Alias = vec_of(int);
