/* ImplLink 变量签名归一化：声明侧用 elaborated-type，定义侧不用。 */
#ifndef ELAB_H
#define ELAB_H

struct ElabNode {
    int v;
};

extern struct ElabNode elab_shared;

#endif // ELAB_H
