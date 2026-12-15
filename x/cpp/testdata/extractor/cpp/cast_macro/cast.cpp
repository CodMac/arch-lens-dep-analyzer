/* 拼接宏包裹的 cast 类型：宏归一化只置空宏名/括号，按原始字节取节点文本会
   混入被置空的 `)`；这类畸形类型文本不得臆造为外部类型 QN。 */

#define WRAP(x) x##_suffix

struct Real {};

void cast_known(void* p) { (Real*)p; }
void cast_paste_unknown(void* p) { (WRAP(Unknown)*)p; }
