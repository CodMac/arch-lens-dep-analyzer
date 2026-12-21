
#include <vector>

enum class USingletonType { LAZY };

template <typename T>
class GMessageManager {};

template <typename T, USingletonType M = USingletonType::LAZY, bool E = false>
class USingleton {
public:
    T value;
};

USingleton<GMessageManager<>, USingletonType::LAZY, false> singleton_;

class Foo {};

std::vector<Foo> foos_;
