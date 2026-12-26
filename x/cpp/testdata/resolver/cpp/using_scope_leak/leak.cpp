#include "leak.h"
// 注意：不 include other.h —— 其中的 rpc::Skeleton 成员别名不可见。

using namespace net;

// `Response` 应解析为 net::Response；类体内 `using Base::Response;` 不能被当成
// 文件级类型别名，否则会退化为 Base::Response::set_result。
void handler(Response& resp)
{
    resp.set_result(200);
}

// `Request` 不应被不可见的 rpc::Skeleton 成员别名抢先展开成 Operation::Request。
void useRequest(Request& req)
{
    req.reset(1);
}
