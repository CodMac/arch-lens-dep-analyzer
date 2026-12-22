#define S "x"
#define MSG "a" "b"
#define WS L"x"
#define RAW R"(a)"
#define A "a"
#define B "b"
const char* p1 = "a" S "b";
const char* p2 = "x" MSG "y";
const wchar_t* p3 = L"a" WS L"b";
const char* p4 = "x" RAW "y";
const char* p5 = A B;
const char* p6 = S;
int n = sizeof S;
