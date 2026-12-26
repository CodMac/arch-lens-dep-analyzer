#define API_NOEXCEPT noexcept
#define TYPE_OF(x) typename x::type

int32 FPS() noexcept;
int GCD(int a, int b);
void LCM() const;

struct S {
    void FLAG() const;
    virtual void PURE() = 0;
};

TYPE_OF(X) v;
