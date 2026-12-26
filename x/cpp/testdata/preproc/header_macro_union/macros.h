#ifndef PREPROC_HEADER_MACRO_UNION_H
#define PREPROC_HEADER_MACRO_UNION_H

// 头文件中定义的小写函数式宏是跨 TU 公共宏：别名链 `BLOCK_SCOPE_` →
// `USING_` → `for` 必须在其它翻译单元里也能解析，不能被项目级并集的
// 「实现文件局部宏」去噪规则丢弃。
#define USING_(init) for (bool once = true; once; once = false) for (init; once; once = false)
#define BLOCK_SCOPE_(init) USING_(init)
// 完整语句宏：展开体自带 do{}while(0)，调用点按普通调用解析即可，不应置空。
#define CHECK_(cond) do { (void)(cond); } while (0)

#endif
