package com.example.rel.heritage_import_precedence.impl;

import com.example.rel.heritage_import_precedence.iface.ChatModel;

/**
 * implements 子句中存在单类型导入 ChatModel，且本类内声明了同名嵌套枚举 ChatModel。
 * 单类型导入优先级必须高于文件内短名，否则 IMPLEMENT 目标会被错绑到嵌套枚举。
 */
public class Impl implements ChatModel {
    public enum ChatModel { X }
}
