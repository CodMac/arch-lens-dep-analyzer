
#define RETURN_TYPE(x) ((x) + 1)

int caller(int x) {
    return (RETURN_TYPE)(x);
}
