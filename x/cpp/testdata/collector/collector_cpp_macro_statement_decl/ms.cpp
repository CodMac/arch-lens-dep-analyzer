
class Handler {
public:
    void setup() {
        CGRAPH_FUNCTION_BEGIN
        CGRAPH_ASSERT_NOT_NULL(this->event_manager_)
    }

    void start() {
        CGRAPH_FUNCTION_BEGIN
        CGRAPH_ASSERT_NOT_NULL(stage_manager_);
    }

    void legal() {
        int y(5);
        CGRAPH_UNIQUE_LOCK lock;
    }

    void* event_manager_;
    void* stage_manager_;
};
