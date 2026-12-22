#define DEPRECATED_MSG(message, ...) __VA_ARGS__

class Widget {
public:
    DEPRECATED_MSG("old member", void legacy(void));
    void keep();
};

void use() {
    DEPRECATED_MSG("old local", int value = 0);
}

DEPRECATED_MSG("old class", class Legacy {
public:
    void run();
});
