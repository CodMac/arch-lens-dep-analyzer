struct S;

struct Param {
    template <typename U>
    typename std::enable_if_t<true, Param &>
    operator=(const char *value);

    template <typename U>
    typename std::enable_if_t<true, Param &>
    operator=(const S &other) noexcept;

    template <typename U>
    typename std::enable_if_t<true, Param &>
    operator=(const Param &other) = delete;

    template <typename U>
    typename std::enable_if_t<true, Param &>
    operator=(Param &&other) = default;

    void assignFrom(Param &q, Param &p) {
        operator=(q);
        operator=(p == q ? p : q);
        operator=('x');
    }
};
