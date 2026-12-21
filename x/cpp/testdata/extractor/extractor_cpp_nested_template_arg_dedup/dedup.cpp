
struct X {};
template <typename T> struct Box {};
template <typename A, typename B> struct Pair {};

Pair<Box<X>, Box<X>> g_pair;
