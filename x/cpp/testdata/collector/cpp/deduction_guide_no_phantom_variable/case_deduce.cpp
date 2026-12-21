template <typename... Args>
struct function {};
template <typename... Args>
function(Args...) -> function<Args...>;
