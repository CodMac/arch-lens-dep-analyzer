#define VNAME(x) prefix_ ## x
#define DEFVAL(e) = typename e::type()
#define REBIND(a, t) typename std::allocator_traits<a>::template rebind_alloc<t>
