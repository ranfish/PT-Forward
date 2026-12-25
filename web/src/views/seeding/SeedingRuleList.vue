<template>
  <div>
    <div style="margin-bottom: 16px; display: flex; justify-content: flex-end">
      <a-button type="primary" @click="openModal()">
        <template #icon><PlusOutlined /></template>
        {{ t('seeding.addRule') }}
      </a-button>
    </div>

    <a-table
      :columns="columns"
      :data-source="rules"
      :loading="loading"
      :pagination="false"
      :scroll="{ x: 1100 }"
      row-key="id"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'enabled'">
          <a-switch :checked="record.enabled" @change="toggleRule(record)" />
        </template>
        <template v-else-if="column.key === 'action'">
          {{ translateActionRecord(record) }}
        </template>
        <template v-else-if="column.key === 'type'">
          {{ translateType(record.type) }}
        </template>
        <template v-else-if="column.key === 'conditions'">
          <template v-if="record.type === 'expr'">
            <a-tag color="purple">{{ t('seeding.exprType') }}</a-tag>
            <span style="color: #666; font-size: 12px">{{ truncate(record.expr, 40) }}</span>
          </template>
          <template v-else>
            <template v-for="(c, i) in parseConditionsForDisplay(record.conditions)" :key="i">
              <a-tag style="margin-bottom: 2px">{{ fieldLabel(c.field) }} {{ opSymbol(c.operator) }} {{ formatCondValue(c.field, c.value) }}</a-tag>
              <span v-if="i < parseConditionsForDisplay(record.conditions).length - 1" style="color: #999; font-size: 11px; margin: 0 2px">{{ record.logic === 'or' ? t('seeding.logicOrShort') : t('seeding.logicAndShort') }}</span>
            </template>
            <span v-if="!record.conditions" style="color: #999">-</span>
          </template>
        </template>
        <template v-if="column.key === 'delete_num'">
          {{ record.delete_num > 0 ? record.delete_num : t('seeding.unlimited') }}
        </template>
        <template v-if="column.key === 'actions'">
          <a-space>
            <a-button type="link" size="small" @click="openModal(record)">{{ t('common.edit') }}</a-button>
            <a-button type="link" size="small" @click="testRule(record.id)">{{ t('common.test') }}</a-button>
            <a-popconfirm :title="t('seeding.deleteRuleConfirm')" @confirm="handleDelete(record.id)">
              <a-button type="link" danger size="small">{{ t('common.delete') }}</a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </template>
    </a-table>

    <a-modal
      v-model:open="modalVisible"
      :title="editingRule ? t('seeding.editRule') : t('seeding.addRule')"
      :confirm-loading="submitting"
      width="640px"
      @ok="handleSubmit"
    >
      <a-form :model="form" layout="vertical">
        <a-form-item :label="t('seeding.ruleAlias')" name="alias" :rules="[{ required: true, message: t('seeding.pleaseInputRuleAlias') }]">
          <a-input v-model:value="form.alias" :placeholder="t('seeding.ruleAlias')" />
        </a-form-item>
        <a-form-item :label="t('common.type')" name="type">
          <a-select v-model:value="form.type" :placeholder="t('common.selectType')">
            <a-select-option value="normal">{{ t('seeding.normalRule') }}</a-select-option>
            <a-select-option value="expr">{{ t('seeding.expression') }}</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item v-if="form.type !== 'expr'" :label="t('seeding.conditionLogic')" name="logic">
          <a-radio-group v-model:value="form.logic" size="small">
            <a-radio-button value="and">{{ t('seeding.logicAnd') }}</a-radio-button>
            <a-radio-button value="or">{{ t('seeding.logicOr') }}</a-radio-button>
          </a-radio-group>
        </a-form-item>
        <a-form-item v-if="form.type !== 'expr'" :label="t('seeding.conditionsJson')" name="conditions">
          <div style="margin-bottom: 8px; display: flex; gap: 8px">
            <a-button size="small" @click="addCondition">{{ t('seeding.addCondition') }}</a-button>
            <a-button size="small" type="dashed" @click="showRawJson = !showRawJson">{{ showRawJson ? t('seeding.hideRawJson') : t('seeding.showRawJson') }}</a-button>
          </div>
          <div v-for="(cond, idx) in conditions" :key="idx" style="display: flex; gap: 8px; margin-bottom: 8px; align-items: center;">
            <a-select v-model:value="cond.field" show-search option-filter-prop="label" style="width: 180px" :placeholder="t('seeding.selectField')" @change="(v: string) => { cond.value = ''; cond.unit = undefined; const u = fieldUnit(v); condUnits[idx] = u === 'size' ? 1 : u === 'speed' ? 0 : 0 }">
              <a-select-option v-for="f in availableFields" :key="f.value" :value="f.value" :label="f.label">
                {{ f.label }} <span style="color: #999; font-size: 11px">({{ f.value }})</span>
              </a-select-option>
            </a-select>
            <a-select v-model:value="cond.operator" style="width: 100px" :placeholder="t('seeding.selectOperator')">
              <a-select-option v-for="op in applicableOperators(cond.field)" :key="op.value" :value="op.value">{{ op.label }}</a-select-option>
            </a-select>
            <template v-if="fieldType(cond.field) === 'bool'">
              <a-switch style="flex: 1" :checked="cond.value === 'true'" @change="(v: boolean) => cond.value = String(v)" />
            </template>
            <template v-else-if="fieldType(cond.field) === 'enum:status'">
              <a-select v-model:value="cond.value" style="flex: 1" :placeholder="t('seeding.conditionValue')">
                <a-select-option v-for="v in statusOptions" :key="v.value" :value="v.value">{{ v.label }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldType(cond.field) === 'enum:discount'">
              <a-select v-model:value="cond.value" style="flex: 1" :placeholder="t('seeding.conditionValue')">
                <a-select-option v-for="v in discountOptions" :key="v.value" :value="v.value">{{ v.label }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldUnit(cond.field) === 'size'">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="t('seeding.conditionValue')" :min="0" />
              <a-select v-model:value="condUnits[idx]" style="width: 70px">
                <a-select-option v-for="(u, ui) in sizeUnits" :key="ui" :value="ui">{{ u.value }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldUnit(cond.field) === 'speed'">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="t('seeding.conditionValue')" :min="0" />
              <a-select v-model:value="condUnits[idx]" style="width: 75px">
                <a-select-option v-for="(u, ui) in speedUnits" :key="ui" :value="ui">{{ u.value }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldDuration(cond.field)">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="t('seeding.conditionValue')" :min="0" />
              <a-select :value="(isDurationUnit(cond.unit) ? cond.unit : DURATION_FALLBACK_UNIT)" style="width: 80px" @change="(u: DurationUnit) => onDurationUnitChange(cond, u)">
                <a-select-option v-for="u in durationUnits" :key="u.value" :value="u.value">{{ u.label }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldUnit(cond.field) === 'progress'">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="'1~100'" :min="0" :max="100" />
              <span style="line-height: 32px; margin-left: 4px; color: #999">%</span>
            </template>
            <template v-else>
              <a-input v-model:value="cond.value" style="flex: 1" :placeholder="fieldHint(cond.field)" />
            </template>
            <a-button type="link" danger size="small" @click="removeCondition(idx)">{{ t('common.delete') }}</a-button>
          </div>
          <a-textarea v-if="showRawJson || conditions.length === 0" v-model:value="form.conditions" :rows="2" :placeholder="'[{&quot;field&quot;:&quot;seed_time&quot;,&quot;operator&quot;:&quot;>=&quot;,&quot;value&quot;:&quot;259200&quot;,&quot;unit&quot;:&quot;hours&quot;}]  ← value=底层秒·unit=minutes/hours/days（缺省=hours）'" style="margin-top: 4px" />
        </a-form-item>
        <a-form-item v-if="form.type === 'expr'" :label="t('seeding.expression')" name="expr">
          <a-textarea v-model:value="form.expr" :rows="3" :placeholder="t('seeding.celExpressionOptional')" />
        </a-form-item>
        <a-form-item :label="t('seeding.action')" name="action">
          <a-select v-model:value="actionMode" :placeholder="t('seeding.selectAction')">
            <a-select-option value="delete">{{ t('seeding.deleteTorrent') }}</a-select-option>
            <a-select-option value="pause">{{ t('seeding.pauseTorrent') }}</a-select-option>
            <a-select-option value="limit_speed">{{ t('seeding.limitSpeed') }}</a-select-option>
            <!-- §59.631 刀3：七新动作族（统一分派引擎·ActionParams JSON 参数） -->
            <a-select-option value="resume">继续做种</a-select-option>
            <a-select-option value="super_seeding">超级做种</a-select-option>
            <a-select-option value="set_category">设置分类</a-select-option>
            <a-select-option value="set_tags">设置标签</a-select-option>
            <!-- §59.652 收缩：set_save_path/recheck 移出下拉（手动专用动作
                 ——IO 风暴/数据移动风险·由用户自行执行）。存量规则回显靠
                 select value 原文显示+保存时配置层 400 校验显性拦截 -->
            <a-select-option value="reannounce">重新宣告</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item v-if="actionMode === 'limit_speed'" :label="t('seeding.speedLimitLabel')">
          <!-- §59.753: 限速值单位可选〔KB/s MB/s——复用 speedUnits 基建+
          条件表单 :113 同款 input+select 模式。原写死 MB/s——小限速值
          0.1MB 只能输 102.4 之外无精确 KB 形态〕。 -->
          <a-input-number v-model:value="form.limit_speed_mb" :min="0" style="flex: 1; min-width: 100px" />
          <a-select v-model:value="limitSpeedUnitIdx" style="width: 75px">
            <a-select-option v-for="(u, ui) in speedUnits" :key="ui" :value="ui">{{ u.value }}</a-select-option>
          </a-select>
        </a-form-item>
        <!-- §59.670 刀4：解除条件（实态门 release 方向——trigger 未中时评估·
             空=永久限速〔当前行为〕。配置不做边界〔照配不误〕——黄条/灰字
             善意引导：限速未配解除=持续生效提醒·非限速动作配解除=不执行提醒） -->
        <a-form-item :label="t('seeding.releaseConditions')">
          <a-alert v-if="actionMode === 'limit_speed' && releaseConditions.length === 0" type="warning" show-icon style="margin-bottom: 8px" :message="t('seeding.releaseYellowBar')" />
          <a-alert v-else-if="actionMode !== 'limit_speed' && releaseConditions.length > 0" type="info" show-icon style="margin-bottom: 8px" :message="t('seeding.releaseGreyNote')" />
          <div style="margin-bottom: 4px; display: flex; gap: 8px; align-items: center">
            <a-button size="small" @click="addReleaseCondition">{{ t('seeding.addReleaseCondition') }}</a-button>
            <a-select v-model:value="form.release_logic" size="small" style="width: 170px">
              <a-select-option value="or">{{ t('seeding.logicOr') }}</a-select-option>
              <a-select-option value="and">{{ t('seeding.logicAnd') }}</a-select-option>
            </a-select>
          </div>
          <div v-for="(cond, idx) in releaseConditions" :key="'rl' + idx" style="display: flex; gap: 8px; margin-bottom: 8px; align-items: center;">
            <a-select v-model:value="cond.field" show-search option-filter-prop="label" style="width: 180px" :placeholder="t('seeding.selectField')">
              <a-select-option v-for="f in availableFields" :key="f.value" :value="f.value" :label="f.label">
                {{ f.label }} <span style="color: #999; font-size: 11px">({{ f.value }})</span>
              </a-select-option>
            </a-select>
            <a-select v-model:value="cond.operator" style="width: 100px" :placeholder="t('seeding.selectOperator')">
              <a-select-option v-for="op in applicableOperators(cond.field)" :key="op.value" :value="op.value">{{ op.label }}</a-select-option>
            </a-select>
            <template v-if="fieldType(cond.field) === 'bool'">
              <a-switch style="flex: 1" :checked="cond.value === 'true'" @change="(v: boolean) => cond.value = String(v)" />
            </template>
            <template v-else-if="fieldType(cond.field) === 'enum:status'">
              <a-select v-model:value="cond.value" style="flex: 1" :placeholder="t('seeding.conditionValue')">
                <a-select-option v-for="v in statusOptions" :key="v.value" :value="v.value">{{ v.label }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldType(cond.field) === 'enum:discount'">
              <a-select v-model:value="cond.value" style="flex: 1" :placeholder="t('seeding.conditionValue')">
                <a-select-option v-for="v in discountOptions" :key="v.value" :value="v.value">{{ v.label }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldUnit(cond.field) === 'size'">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="t('seeding.conditionValue')" :min="0" />
              <a-select v-model:value="releaseCondUnits[idx]" style="width: 70px">
                <a-select-option v-for="(u, ui) in sizeUnits" :key="ui" :value="ui">{{ u.value }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldUnit(cond.field) === 'speed'">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="t('seeding.conditionValue')" :min="0" />
              <a-select v-model:value="releaseCondUnits[idx]" style="width: 75px">
                <a-select-option v-for="(u, ui) in speedUnits" :key="ui" :value="ui">{{ u.value }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldDuration(cond.field)">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="t('seeding.conditionValue')" :min="0" />
              <a-select :value="(isDurationUnit(cond.unit) ? cond.unit : DURATION_FALLBACK_UNIT)" style="width: 80px" @change="(u: DurationUnit) => onDurationUnitChange(cond, u)">
                <a-select-option v-for="u in durationUnits" :key="u.value" :value="u.value">{{ u.label }}</a-select-option>
              </a-select>
            </template>
            <template v-else-if="fieldUnit(cond.field) === 'progress'">
              <a-input-number v-model:value="cond.value" style="flex: 1; min-width: 100px" :placeholder="'1~100'" :min="0" :max="100" />
              <span style="line-height: 32px; margin-left: 4px; color: #999">%</span>
            </template>
            <template v-else>
              <a-input v-model:value="cond.value" style="flex: 1" :placeholder="fieldHint(cond.field)" />
            </template>
            <a-button type="link" danger size="small" @click="removeReleaseCondition(idx)">{{ t('common.delete') }}</a-button>
          </div>
          <div v-if="releaseConditions.length === 0" style="color: #999; font-size: 12px">{{ t('seeding.releaseEmptyHint') }}</div>
          <div style="color: #999; font-size: 12px; margin-top: 2px">{{ t('seeding.releaseScopeNote') }}</div>
        </a-form-item>
        <!-- §59.631 刀3：七新动作的 ActionParams 参数（条件性显示） -->
        <a-form-item v-if="actionMode === 'super_seeding'" label="超级做种">
          <a-switch v-model:checked="actionParams.enable" />
        </a-form-item>
        <a-form-item v-if="actionMode === 'set_category'" label="分类名">
          <a-input v-model:value="actionParams.category" placeholder="如 my-category" />
        </a-form-item>
        <a-form-item v-if="actionMode === 'set_tags'" label="标签（逗号分隔）">
          <a-input v-model:value="actionParams.tagsInput" placeholder="如 tag1,tag2" />
        </a-form-item>
        <a-form-item v-if="actionMode === 'set_save_path'" label="新保存路径">
          <a-input v-model:value="actionParams.save_path" placeholder="如 /PT10/new-dir" />
        </a-form-item>
        <a-form-item :label="t('seeding.priority')" name="priority">
          <a-input-number v-model:value="form.priority" :min="0" style="width: 100%" />
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item :label="t('common.enable')">
              <a-switch v-model:checked="form.enabled" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item :label="t('seeding.deleteNum')">
              <a-input-number v-model:value="form.delete_num" :min="0" style="width: 100%" />
              <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('seeding.deleteNumHint') }}</div>
            </a-form-item>
          </a-col>
        </a-row>
        <a-collapse :bordered="false" style="margin-top: 8px; background: transparent">
          <a-collapse-panel key="advanced" :header="t('seeding.advancedOptions')">
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('seeding.fitTime')">
                  <DurationInput v-model:display="fitTimeDisplay" v-model:unit="fitTimeUnit" :min="0" />
                  <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('seeding.fitTimeHint') }}</div>
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item :label="t('seeding.reannounceBefore')">
                  <a-switch v-model:checked="form.reannounce_before" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('seeding.reannounceWaitMs')">
                  <a-input-number v-model:value="form.reannounce_wait_ms" :min="0" style="width: 100%" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item :label="t('seeding.reannounceRetries')">
                  <a-input-number v-model:value="form.reannounce_retries" :min="0" style="width: 100%" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('seeding.reannounceIntervalMs')">
                  <a-input-number v-model:value="form.reannounce_interval_ms" :min="0" style="width: 100%" />
                </a-form-item>
              </a-col>
              <a-col v-if="actionMode === 'delete'" :span="24">
                <a-form-item :label="t('seeding.deleteCompanions')">
                  <a-radio-group v-model:value="form.delete_companions">
                    <a-radio :value="true">{{ t('seeding.deleteCompanionsOn') }}</a-radio>
                    <a-radio :value="false">{{ t('seeding.deleteCompanionsOff') }}</a-radio>
                  </a-radio-group>
                  <div v-if="!form.delete_companions" style="font-size: 12px; color: #999; margin-top: 4px;">{{ t('seeding.deleteCompanionsHint') }}</div>
                </a-form-item>
              </a-col>
            </a-row>
          </a-collapse-panel>
        </a-collapse>
      </a-form>
    </a-modal>

    <!-- §59.31: 站点删种检测关键词（从 /seeding/scoring 迁入——本质是删种规则的判定材料） -->
    <a-card :title="t('seeding.unregisteredKeywordsTitle')" style="margin-top: 16px">
      <div style="margin-bottom: 8px; display: flex; gap: 8px; align-items: center">
        <a-input
          v-model:value="newKeyword"
          :placeholder="t('seeding.unregisteredKeywordsPlaceholder')"
          style="width: 300px"
          @press-enter="addKeyword"
        />
        <a-button type="primary" size="small" @click="addKeyword">{{ t('common.add') }}</a-button>
        <a-button size="small" :loading="keywordsSaving" @click="saveKeywords">{{ t('common.save') }}</a-button>
      </div>
      <div>
        <a-tag
          v-for="(kw, i) in unregisteredKeywords"
          :key="i"
          :closable="!isBuiltinKeyword(kw)"
          style="margin-bottom: 4px"
          @close.prevent="removeKeyword(i)"
        >
          {{ kw }}
        </a-tag>
      </div>
      <div style="color: #999; font-size: 12px; margin-top: 8px">{{ t('seeding.unregisteredKeywordsHint') }}</div>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import { useI18n } from 'vue-i18n'
import { PlusOutlined } from '@ant-design/icons-vue'
import { deleteRulesApi, seedingApi } from '@/api/seeding'
import type { DeleteRule } from '@/api/types'
import DurationInput from '@/components/DurationInput.vue'
import { durationStoreValue, durationDisplayValue, convertDuration, smartDurationUnit, isDurationUnit } from '@/utils/duration'
import type { DurationUnit } from '@/utils/duration'
import { sizeUnits, speedUnits, bytesToSpeedInput, speedInputToBytes } from '@/composables/useUnitFactor'

const { t } = useI18n()
const loading = ref(false)
const showRawJson = ref(false)

// ==================== §59.31 站点删种检测关键词 ====================
const unregisteredKeywords = ref<string[]>([])
const defaultKeywords = ref<string[]>([])
const newKeyword = ref('')
const keywordsSaving = ref(false)

// §59.802: 内置关键词不可删除（后端锁死 + 前端禁用关闭按钮）
function isBuiltinKeyword(kw: string) {
  const k = kw.trim().toLowerCase()
  return defaultKeywords.value.some((d) => d.trim().toLowerCase() === k)
}

async function fetchUnregisteredKeywords() {
  try {
    const resp = await seedingApi.getUnregisteredKeywords()
    unregisteredKeywords.value = resp.data?.data?.keywords || []
    defaultKeywords.value = resp.data?.data?.default_keywords || []
  } catch {
    unregisteredKeywords.value = []
    defaultKeywords.value = []
  }
}

function addKeyword() {
  const kw = newKeyword.value.trim()
  newKeyword.value = ''
  if (!kw) return
  if (unregisteredKeywords.value.includes(kw)) return
  unregisteredKeywords.value.push(kw)
}

function removeKeyword(i: number) {
  const kw = unregisteredKeywords.value[i]
  if (kw !== undefined && isBuiltinKeyword(kw)) return
  unregisteredKeywords.value.splice(i, 1)
}

async function saveKeywords() {
  keywordsSaving.value = true
  try {
    await seedingApi.updateUnregisteredKeywords(unregisteredKeywords.value)
    message.success(t('common.saveSuccess'))
  } catch (e: unknown) {
    message.error((e as Error).message)
    // §59.802: 保存失败回滚列表（防本地删除假象滞留）
    await fetchUnregisteredKeywords()
  } finally {
    keywordsSaving.value = false
  }
}

const actionLabels: Record<string, string> = {
  delete: t('seeding.deleteTorrent'),
  pause: t('seeding.pauseTorrent'),
  limit_speed: t('seeding.limitSpeed'),
}

function translateActionRecord(record: DeleteRule): string {
  if (record.action === 'delete') {
    return record.delete_companions
      ? t('seeding.deleteWithFiles')
      : t('seeding.deleteCompanionsOff')
  }
  return actionLabels[record.action] || record.action
}

const typeLabels: Record<string, string> = {
  normal: t('seeding.conditionType'),
  expr: t('seeding.exprType'),
}

function translateType(type: string): string {
  return typeLabels[type] || type
}

const modalVisible = ref(false)
const submitting = ref(false)
const editingRule = ref<DeleteRule | null>(null)
const rules = ref<DeleteRule[]>([])

// §59.631 刀3：新动作 ActionParams（提交时序列化进 form.action_params）
const actionParams = ref({ enable: false, category: '', tagsInput: '', save_path: '' })

const form = reactive({
  alias: '',
  type: 'normal',
  logic: 'and',
  conditions: '',
  expr: '',
  action: 'delete',
  priority: 0,
  enabled: true,
  delete_num: 1,
  fit_time: 0,
  limit_speed_mb: 0,
  reannounce_before: true,
  reannounce_wait_ms: 2000,
  reannounce_retries: 2,
  reannounce_interval_ms: 3000,
  delete_companions: true,
  // §59.670 刀4：解除条件（实态门 release 方向——空=永久限速·当前行为）
  release_conditions: '',
  release_logic: 'or',
})

// §59.652 手动专用收缩：set_save_path/recheck 不再提供下拉选项（新建/
// 改选不可达）——但类型与 validActions 保留全十（存量规则编辑回显
// 兼容：错显 delete→保存静默改动作=§59.631 刀3 回归审核②同坑不二踩；
// 存量保存被配置层校验 400 显性拦截——提示改配置）。
const actionMode = ref<'delete' | 'pause' | 'limit_speed' | 'resume' | 'super_seeding' | 'set_category' | 'set_tags' | 'set_save_path' | 'reannounce' | 'recheck'>('delete')

interface ConditionItem { field: string; operator: string; value: string; unit?: string }
const conditions = ref<ConditionItem[]>([])
const condUnits = ref<number[]>([])
// §59.670 刀4：解除条件编辑态（镜像 conditions——实态门 release 方向的
// 用户配置面。工具函数参数化复用〔conditionsToJSON(conds, units)〕·
// 模板行镜像复制〔抽组件对未测试编辑器风险大于复制——复用判定〕）
const releaseConditions = ref<ConditionItem[]>([])
const releaseCondUnits = ref<number[]>([])

const statusOptions = [
  { value: 'seeding', label: t('seeding.seedingStatus') },
  { value: 'paused_free_end', label: t('seeding.pausedFreeEnd') },
  { value: 'paused_rule', label: t('seeding.pausedRule') },
  { value: 'stopped', label: t('seeding.stoppedStatus') },
]

const discountOptions = [
  { value: 'free', label: t('seeding.free') },
  { value: '2x_free', label: '2x Free' },
  { value: '2x_up', label: '2x Up' },
  { value: '2x_50', label: '50% + 2x Up' },
  { value: '50%', label: '50%' },
  { value: '30%', label: '30%' },
  { value: 'none', label: t('seeding.noDiscount') },
]

// §59.596 时长字段标记：duration=字段底层单位（'seconds'|'hours'）·
// 条件值落库恒底层单位（求值零改动）·前端按 unit 键（minutes/hours/days）
// 换算显示。存量无 unit=小时缺省（与旧 ÷3600 回显逐字一致零惊扰）。
type FieldDuration = 'seconds' | 'hours'
const fieldMeta: Record<string, { type: string; hint: string; unit?: string; duration?: FieldDuration }> = {
  site_name: { type: 'text', hint: '' },
  status: { type: 'enum:status', hint: '' },
  is_free: { type: 'bool', hint: '' },
  has_hr: { type: 'bool', hint: '' },
  hr_seed_time_h: { type: 'number', hint: '', duration: 'hours' },
  discount: { type: 'enum:discount', hint: '' },
  free_level: { type: 'text', hint: '' },
  client_id: { type: 'text', hint: '' },
  torrent_id: { type: 'text', hint: '' },
  source: { type: 'text', hint: '' },
  last_action_by: { type: 'text', hint: '' },
  unregistered: { type: 'bool', hint: '' },
  unregistered_msg: { type: 'text', hint: '' },
  subscription_id: { type: 'text', hint: '' },
  name: { type: 'text', hint: '' },
  seed_time: { type: 'number', hint: '', duration: 'seconds' },
  size: { type: 'number', hint: '', unit: 'size' },
  totalSize: { type: 'number', hint: '', unit: 'size' },
  progress: { type: 'number', hint: '1~100', unit: 'progress' },
  state: { type: 'text', hint: '' },
  uploaded: { type: 'number', hint: '', unit: 'size' },
  uploadSpeed: { type: 'number', hint: '', unit: 'speed' },
  downloadSpeed: { type: 'number', hint: '', unit: 'speed' },
  ratio: { type: 'number', hint: '' },
  downloadUploadRatio: { type: 'number', hint: '' },
  category: { type: 'text', hint: '' },
  tags: { type: 'text', hint: '' },
  savePath: { type: 'text', hint: '' },
  seeder: { type: 'number', hint: '' },
  leecher: { type: 'number', hint: '' },
  is_finished: { type: 'bool', hint: '' },
  is_paused: { type: 'bool', hint: '' },
  downloaded: { type: 'number', hint: '', unit: 'size' },
  error: { type: 'text', hint: '' },
  tracker_url: { type: 'text', hint: '' },
  addedTime: { type: 'number', hint: '', duration: 'seconds' },
  freeRemainSec: { type: 'number', hint: '', duration: 'seconds' },
  hrRemainSec: { type: 'number', hint: '', duration: 'seconds' },
  freeSpace: { type: 'number', hint: '', unit: 'size' },
  totalSpace: { type: 'number', hint: '', unit: 'size' },
  diskUsedPercent: { type: 'number', hint: '%', unit: 'percent' },
  scoringScore: { type: 'number', hint: '' },
  scoringRank: { type: 'number', hint: '' },
  lowScoreCount: { type: 'number', hint: '' },
  hour: { type: 'number', hint: '0~23' },
  activeUploads: { type: 'number', hint: '' },
  activeDownloads: { type: 'number', hint: '' },
  globalUploadSpeed: { type: 'number', hint: '', unit: 'speed' },
  globalDownloadSpeed: { type: 'number', hint: '', unit: 'speed' },
}

function fieldType(field: string): string {
  return fieldMeta[field]?.type || 'text'
}

function fieldHint(field: string): string {
  const u = fieldUnit(field)
  if (u === 'size') return ''
  if (u === 'speed') return ''
  if (u === 'percent') return '%'
  if (u === 'progress') return '%'
  return fieldMeta[field]?.hint || t('seeding.conditionValue')
}

function fieldUnit(field: string): string {
  return fieldMeta[field]?.unit || ''
}

// §59.596: 时长字段底层单位（'seconds'|'hours'|undefined——非时长字段）。
function fieldDuration(field: string): FieldDuration | undefined {
  return fieldMeta[field]?.duration
}

// §59.596: 时长单位下拉（分/时/天三选——用户定案不加秒）。
const durationUnits: { value: DurationUnit; label: string }[] = [
  { value: 'minutes', label: t('seeding.unitMinutes') },
  { value: 'hours', label: t('seeding.unitHours') },
  { value: 'days', label: t('seeding.unitDays') },
]

// 条件缺省回显单位：无 unit 的存量=小时（与旧 ÷3600 行为逐字一致）。
const DURATION_FALLBACK_UNIT: DurationUnit = 'hours'

function durationBaseSeconds(base: FieldDuration): number {
  return base === 'hours' ? 3600 : 1
}

// §59.596 决策②: 切换单位自动换算显示值（30 分 → 切小时 = 0.5·4 位小数）。
function onDurationUnitChange(cond: ConditionItem, newUnit: DurationUnit) {
  const oldUnit: DurationUnit = isDurationUnit(cond.unit) ? cond.unit : DURATION_FALLBACK_UNIT
  const n = Number(cond.value)
  if (cond.value !== '' && Number.isFinite(n)) {
    cond.value = String(convertDuration(n, oldUnit, newUnit))
  }
  cond.unit = newUnit
}

// §59.753 方案1: sizeUnits/speedUnits 收编共享 composable〔useUnitFactor
// 单源——原本地副本删〕。限速值单位索引（默认 1=MB/s——回显智能切换）。
const limitSpeedUnitIdx = ref(1)

function displayValueForField(field: string, storeVal: string, unitIdx: number): string {
  const u = fieldUnit(field)
  if (!u || storeVal === '' || storeVal === undefined) return storeVal
  const n = parseFloat(storeVal)
  if (isNaN(n)) return storeVal
  if (u === 'size') {
    const units = sizeUnits
    const idx = unitIdx >= 0 && unitIdx < units.length ? unitIdx : 1
    return String(n / units[idx].factor)
  }
  if (u === 'speed') {
    const units = speedUnits
    const idx = unitIdx >= 0 && unitIdx < units.length ? unitIdx : 0
    return String(n / units[idx].factor)
  }
  if (u === 'progress') {
    return String(Math.round(n * 10000) / 100)
  }
  return storeVal
}

function storeValueFromDisplay(field: string, displayVal: string, unitIdx: number): string {
  const u = fieldUnit(field)
  if (!u || displayVal === '') return displayVal
  const n = parseFloat(displayVal)
  if (isNaN(n)) return displayVal
  if (u === 'size') {
    const units = sizeUnits
    const idx = unitIdx >= 0 && unitIdx < units.length ? unitIdx : 1
    return String(Math.round(n * units[idx].factor))
  }
  if (u === 'speed') {
    const units = speedUnits
    const idx = unitIdx >= 0 && unitIdx < units.length ? unitIdx : 0
    return String(Math.round(n * units[idx].factor))
  }
  if (u === 'progress') {
    const clamped = Math.min(100, Math.max(0, n))
    return String(Math.round(clamped) / 100)
  }
  return displayVal
}

function inferUnitIndex(field: string, storeVal: string): number {
  const u = fieldUnit(field)
  if (!u) return 0
  const n = parseFloat(storeVal)
  if (isNaN(n) || n === 0) {
    if (u === 'size') return 1
    if (u === 'speed') return 0
    return 0
  }
  if (u === 'size') {
    if (n >= 1024 * 1024 * 1024 * 1024) return 2
    if (n >= 1024 * 1024 * 1024) return 1
    return 0
  }
  if (u === 'speed') {
    if (n >= 1024 * 1024) return 1
    return 0
  }
  return 0
}

function applicableOperators(field: string): { value: string; label: string }[] {
  const ft = fieldType(field)
  if (ft === 'bool') {
    return [{ value: '==', label: '=' }]
  }
  if (ft === 'number') {
    return [
      { value: '>', label: '>' },
      { value: '>=', label: '≥' },
      { value: '<', label: '<' },
      { value: '<=', label: '≤' },
      { value: '==', label: '=' },
      { value: '!=', label: '≠' },
    ]
  }
  if (ft.startsWith('enum:')) {
    return [
      { value: '==', label: '=' },
      { value: '!=', label: '≠' },
    ]
  }
  return [
    { value: '==', label: '=' },
    { value: '!=', label: '≠' },
    { value: 'contains', label: t('seeding.opContains') },
    { value: 'not_contains', label: t('seeding.opNotContains') },
    { value: 'includeIn', label: t('seeding.opIncludeIn') },
    { value: 'notIncludeIn', label: t('seeding.opNotIncludeIn') },
    { value: 'regExp', label: t('seeding.opRegExp') },
    { value: 'notRegExp', label: t('seeding.opNotRegExp') },
  ]
}

function fieldLabel(field: string): string {
  const f = availableFields.find(x => x.value === field)
  return f ? f.label : field
}

function opSymbol(op: string): string {
  const map: Record<string, string> = { '==': '=', '!=': '≠', '>=': '≥', '<=': '≤', '>': '>', '<': '<', 'contains': '∋', 'not_contains': '∌', 'includeIn': 'in', 'notIncludeIn': '∉', 'regExp': '~', 'notRegExp': '!~' }
  return map[op] || op
}

function formatCondValue(field: string, storeVal: string): string {
  if (!storeVal) return storeVal
  const u = fieldUnit(field)
  if (u === 'hours') {
    const h = Number(storeVal) / 3600
    return String(Math.round(h * 100) / 100) + 'h'
  }
  if (u === 'size') {
    const idx = inferUnitIndex(field, storeVal)
    const val = Number(storeVal) / sizeUnits[idx].factor
    return (Math.round(val * 100) / 100) + ' ' + sizeUnits[idx].value
  }
  if (u === 'speed') {
    const idx = inferUnitIndex(field, storeVal)
    const val = Number(storeVal) / speedUnits[idx].factor
    return (Math.round(val * 100) / 100) + ' ' + speedUnits[idx].value
  }
  if (u === 'progress') {
    const pct = Math.round(Number(storeVal) * 100)
    return pct + '%'
  }
  return storeVal
}

// §59.596 fit_time（规则级字段·无 JSON 通道不持久 unit）：输入可选单位换算
// 落秒·回显 smartDurationUnit 智能选单位（用户确认案 a）。
const fitTimeDisplay = ref(0)
const fitTimeUnit = ref<DurationUnit>('minutes')


function parseConditionsForDisplay(json: string): ConditionItem[] {
  if (!json) return []
  try {
    return JSON.parse(json)
  } catch {
    return []
  }
}

const availableFields = [
  { value: 'site_name', label: t('seeding.fieldSiteName') },
  { value: 'status', label: t('seeding.fieldStatus') },
  { value: 'is_free', label: t('seeding.fieldIsFree') },
  { value: 'free_level', label: t('seeding.fieldFreeLevel') },
  { value: 'has_hr', label: t('seeding.fieldHasHR') },
  { value: 'hr_seed_time_h', label: t('seeding.fieldHRSeedTime') },
  { value: 'discount', label: t('seeding.fieldDiscount') },
  { value: 'client_id', label: t('seeding.fieldClientID') },
  { value: 'torrent_id', label: t('seeding.fieldTorrentID') },
  { value: 'source', label: t('seeding.fieldSource') },
  { value: 'last_action_by', label: t('seeding.fieldLastActionBy') },
  { value: 'unregistered', label: t('seeding.fieldUnregistered') },
  { value: 'unregistered_msg', label: t('seeding.fieldUnregisteredMsg') },
  { value: 'subscription_id', label: t('seeding.fieldSubscriptionID') },
  { value: 'name', label: t('seeding.fieldTorrentName') },
  { value: 'seed_time', label: t('seeding.fieldSeedTime') },
  { value: 'publishedTime', label: '发布时长（秒·§59.631·零=未发布恒不中）' },
  { value: 'size', label: t('seeding.fieldSize') },
  { value: 'totalSize', label: t('seeding.fieldTotalSize') },
  { value: 'progress', label: t('seeding.fieldProgress') },
  { value: 'state', label: t('seeding.fieldState') },
  { value: 'uploaded', label: t('seeding.fieldUploaded') },
  { value: 'uploadSpeed', label: t('seeding.fieldUploadSpeed') },
  { value: 'downloadSpeed', label: t('seeding.fieldDownloadSpeed') },
  { value: 'ratio', label: t('seeding.fieldRatio') },
  { value: 'downloadUploadRatio', label: t('seeding.fieldDownloadUploadRatio') },
  { value: 'category', label: t('seeding.fieldCategory') },
  { value: 'tags', label: t('seeding.fieldTags') },
  { value: 'savePath', label: t('seeding.fieldSavePath') },
  { value: 'seeder', label: t('seeding.fieldSeeder') },
  { value: 'leecher', label: t('seeding.fieldLeecher') },
  { value: 'is_finished', label: t('seeding.fieldIsFinished') },
  { value: 'is_paused', label: t('seeding.fieldIsPaused') },
  { value: 'downloaded', label: t('seeding.fieldDownloaded') },
  { value: 'error', label: t('seeding.fieldError') },
  { value: 'tracker_url', label: t('seeding.fieldTrackerURL') },
  { value: 'addedTime', label: t('seeding.fieldAddedTime') },
  { value: 'freeRemainSec', label: t('seeding.fieldFreeRemain') },
  { value: 'hrRemainSec', label: t('seeding.fieldHRRemain') },
  { value: 'freeSpace', label: t('seeding.fieldFreeSpace') },
  { value: 'totalSpace', label: t('seeding.fieldTotalSpace') },
  { value: 'diskUsedPercent', label: t('seeding.fieldDiskUsedPercent') },
  { value: 'scoringScore', label: t('seeding.fieldScoringScore') },
  { value: 'scoringRank', label: t('seeding.fieldScoringRank') },
  { value: 'lowScoreCount', label: t('seeding.fieldLowScoreCount') },
  { value: 'hour', label: t('seeding.fieldHour') },
  { value: 'activeUploads', label: t('seeding.fieldActiveUploads') },
  { value: 'activeDownloads', label: t('seeding.fieldActiveDownloads') },
  { value: 'globalUploadSpeed', label: t('seeding.fieldGlobalUploadSpeed') },
  { value: 'globalDownloadSpeed', label: t('seeding.fieldGlobalDownloadSpeed') },
]

function addCondition() {
  // §59.596 决策②: 新条件时长单位默认=分（存量字段选定后由模板按 duration 呈现）
  conditions.value.push({ field: '', operator: '==', value: '', unit: 'minutes' })
  condUnits.value.push(0)
}

function removeCondition(idx: number) {
  conditions.value.splice(idx, 1)
  condUnits.value.splice(idx, 1)
}

// §59.670 刀4：解除条件增删（镜像 add/remove——初始逻辑=且〔或太宽〕？
// 否——后端默认 or（任一命中即解除·宽松方向）·编辑器默认对齐后端语义）
function addReleaseCondition() {
  releaseConditions.value.push({ field: '', operator: '==', value: '', unit: 'minutes' })
  releaseCondUnits.value.push(0)
}

function removeReleaseCondition(idx: number) {
  releaseConditions.value.splice(idx, 1)
  releaseCondUnits.value.splice(idx, 1)
}

// releaseConditionsToJSON §59.670 刀4：解除条件 JSON（参数化复用 conditionsToJSON）
function releaseConditionsToJSON(): string {
  return conditionsToJSON(releaseConditions.value, releaseCondUnits.value)
}

// conditionsToJSON §59.670 刀4：参数化（trigger/release 两编辑器共用——
// 默认参数=trigger 编辑器·调用方零改动）。
function conditionsToJSON(conds: ConditionItem[] = conditions.value, units: number[] = condUnits.value): string {
  if (conds.length === 0) return ''
  return JSON.stringify(conds.map((c, i) => {
    const dur = fieldDuration(c.field)
    if (dur && c.value) {
      // §59.596: UI 原子「数值+单位」→ 落库恒字段底层单位（求值零改动）。
      // unit 键随条件持久（回显还原「0.5 天」形态）·缺省=小时（存量语义）。
      const unit: DurationUnit = isDurationUnit(c.unit) ? c.unit : DURATION_FALLBACK_UNIT
      const storeVal = durationStoreValue(Number(c.value), unit, durationBaseSeconds(dur))
      return { ...c, value: String(storeVal), unit }
    }
    if ((fieldMeta[c.field]?.unit === 'size' || fieldMeta[c.field]?.unit === 'speed') && c.value) {
      const storeVal = storeValueFromDisplay(c.field, c.value, units[i] ?? 0)
      return { ...c, value: storeVal }
    }
    if (fieldMeta[c.field]?.unit === 'progress' && c.value) {
      const storeVal = storeValueFromDisplay(c.field, c.value, 0)
      return { ...c, value: storeVal }
    }
    // 非时长字段剔除残留 unit（字段切换残留·JSON 形态与旧行为一致）
    // eslint-disable-next-line @typescript-eslint/no-unused-vars
    const { unit: _omit, ...rest } = c
    return rest
  }))
}

function parseConditions(json: string): ConditionItem[] {
  if (!json) return []
  try {
    const parsed = JSON.parse(json)
    const units: number[] = []
    const items = parsed.map((c: ConditionItem) => {
      const dur = fieldDuration(c.field)
      if (dur && c.value) {
        // §59.596: 按持久 unit 还原「数值+单位」形态（存 0.5 天回显 0.5 天）。
        // 存量无 unit=小时缺省（864000→240——与旧 ÷3600 行为逐字一致零惊扰）。
        const unit: DurationUnit = isDurationUnit(c.unit) ? c.unit : DURATION_FALLBACK_UNIT
        const display = durationDisplayValue(Number(c.value), unit, durationBaseSeconds(dur))
        return { ...c, value: String(display), unit }
      }
      if ((fieldMeta[c.field]?.unit === 'size' || fieldMeta[c.field]?.unit === 'speed') && c.value) {
        units.push(inferUnitIndex(c.field, c.value))
        const display = displayValueForField(c.field, c.value, units[units.length - 1])
        return { ...c, value: display }
      }
      if (fieldMeta[c.field]?.unit === 'progress' && c.value) {
        units.push(0)
        const display = displayValueForField(c.field, c.value, 0)
        return { ...c, value: display }
      }
      units.push(0)
      return c
    })
    condUnits.value = units
    return items
  } catch {
    return []
  }
}

function truncate(s: string, n: number): string {
  if (!s) return ''
  return s.length > n ? s.substring(0, n) + '...' : s
}

const columns = [
  { title: t('seeding.alias'), dataIndex: 'alias', key: 'alias', width: 200 },
  { title: t('seeding.condition'), key: 'conditions', width: 300, ellipsis: true },
  { title: t('seeding.action'), dataIndex: 'action', key: 'action', width: 100 },
  { title: t('seeding.priorityShort'), dataIndex: 'priority', key: 'priority', width: 90 },
  { title: t('seeding.deleteNum'), key: 'delete_num', width: 120 },
  { title: t('common.enabledStatus'), key: 'enabled', width: 60 },
  { title: t('common.actions'), key: 'actions', width: 160, fixed: 'right' as const },
]

async function fetchRules() {
  loading.value = true
  try {
    const resp = await deleteRulesApi.list()
    const body = resp.data.data
    rules.value = body?.items ?? []
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    loading.value = false
  }
}

function openModal(record?: DeleteRule) {
  editingRule.value = record || null
  showRawJson.value = false
  if (record) {
    // §59.631 刀3（回归审核②修）：全十动作回显（原三旧分支——七新动作
    // 编辑时错显 delete→保存静默改动作=数据破坏）
    const validActions = ['delete', 'pause', 'limit_speed', 'resume', 'super_seeding', 'set_category', 'set_tags', 'set_save_path', 'reannounce', 'recheck']
    let mode: string = 'delete'
    if (validActions.includes(record.action)) mode = record.action
    actionMode.value = mode as any
    // ActionParams 回填（编辑时参数表单不再空白——保存不丢参数）
    try {
      const ap = JSON.parse(record.action_params || '{}')
      actionParams.value = {
        enable: !!ap.enable,
        category: ap.category || '',
        tagsInput: Array.isArray(ap.tags) ? ap.tags.join(',') : '',
        save_path: ap.save_path || '',
      }
    } catch {
      actionParams.value = { enable: false, category: '', tagsInput: '', save_path: '' }
    }

    Object.assign(form, {
      alias: record.alias || '',
      type: record.type || 'normal',
      logic: record.logic === 'or' ? 'or' : 'and',
      conditions: record.conditions || '',
      expr: record.expr || '',
      action: record.action || 'delete',
      priority: record.priority || 0,
      enabled: record.enabled ?? true,
      delete_num: record.delete_num ?? 1,
      fit_time: record.fit_time ?? 0,
      // §59.753 方案1: 回显换 composable 单源〔bytesToSpeedInput 智能选档〕。
      limit_speed_mb: (() => {
        const r = bytesToSpeedInput(record.limit_speed_bytes ?? 0)
        limitSpeedUnitIdx.value = r.unitIdx
        return r.value
      })(),
      reannounce_before: record.reannounce_before ?? true,
      reannounce_wait_ms: record.reannounce_wait_ms ?? 2000,
      reannounce_retries: record.reannounce_retries ?? 2,
      reannounce_interval_ms: record.reannounce_interval_ms ?? 3000,
      delete_companions: record.delete_companions !== undefined ? record.delete_companions : true,
      release_conditions: record.release_conditions || '',
      release_logic: record.release_logic === 'and' ? 'and' : 'or',
    })
    conditions.value = parseConditions(record.conditions || '')
    // §59.670 刀4：解除条件回填（编辑器还原——含 §59.596 unit 形态）
    releaseConditions.value = parseConditions(record.release_conditions || '')
    releaseCondUnits.value = releaseConditions.value.map(() => 0)
    // §59.596: fit_time 智能回显（秒 → 按量级选单位显示）
    fitTimeUnit.value = smartDurationUnit(record.fit_time ?? 0)
    fitTimeDisplay.value = durationDisplayValue(record.fit_time ?? 0, fitTimeUnit.value, 1)
  } else {
    actionMode.value = 'delete'
    Object.assign(form, { alias: '', type: 'normal', logic: 'and', conditions: '', expr: '', action: 'delete', priority: 0, enabled: true, delete_num: 1, fit_time: 0, limit_speed_mb: 0, reannounce_before: true, reannounce_wait_ms: 2000, reannounce_retries: 2, reannounce_interval_ms: 3000, delete_companions: true, release_conditions: '', release_logic: 'or' })
    conditions.value = []
    releaseConditions.value = []
    releaseCondUnits.value = []
    fitTimeUnit.value = 'minutes'
    fitTimeDisplay.value = 0
  }
  modalVisible.value = true
}

async function handleSubmit() {
  submitting.value = true
  try {
    if (form.type !== 'expr' && conditions.value.length > 0) {
      form.conditions = conditionsToJSON()
    }
    // §59.670 刀4：解除条件落 JSON（空数组=空串=不解除〔update 语义：传空
    // 串即清除解除〕——「解除条件全删后保存」路径：编辑器空→JSON 空
    // →payload 空串 → 后端 presence 更新清除 ✓ 闭环）
    form.release_conditions = releaseConditionsToJSON()
    // §59.596: fit_time 显示值按单位换算落秒（0=立即语义 0×any=0 天然兼容）
    form.fit_time = durationStoreValue(fitTimeDisplay.value, fitTimeUnit.value, 1)
    // §59.753 方案1: 提交换 composable 单源〔speedInputToBytes〕。
    const payload = { ...form, limit_speed_bytes: speedInputToBytes(form.limit_speed_mb || 0, limitSpeedUnitIdx.value) }
    // §59.631 刀3：新动作 ActionParams 组装
    const ap: Record<string, unknown> = {}
    switch (actionMode.value) {
      case 'super_seeding': ap.enable = actionParams.value.enable; break
      case 'set_category': ap.category = actionParams.value.category; break
      case 'set_tags': ap.tags = actionParams.value.tagsInput.split(',').map((x: string) => x.trim()).filter(Boolean); break
      case 'set_save_path': ap.save_path = actionParams.value.save_path; break
    }
    (payload as Record<string, unknown>).action_params = JSON.stringify(ap)
    delete (payload as Record<string, unknown>).limit_speed_mb
    // §59.631 联合回归修：七新动作的 action 直传（actionMode 值=action 值一一
    // 对应——原 switch 只三 case·七新选后 payload.action 保持初始 'delete'
    // 〔静默改动作——与②同族·更直接〕）
    payload.action = actionMode.value
    if (editingRule.value) {
      await deleteRulesApi.update(editingRule.value.id, payload)
    } else {
      await deleteRulesApi.create(payload)
    }
    message.success(t('common.operationSuccess'))
    modalVisible.value = false
    fetchRules()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}

async function handleDelete(id: number) {
  try {
    await deleteRulesApi.delete(id)
    message.success(t('common.deleted'))
    fetchRules()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

async function testRule(id: number) {
  try {
    const resp = await deleteRulesApi.test(id)
    const result = resp.data.data
    message.success(t('seeding.matchedResult', { matched: result?.matched ? 1 : 0, total: result?.torrentsAffected || 0 }))
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

async function toggleRule(record: DeleteRule) {
  try {
    await deleteRulesApi.update(record.id, { ...record, enabled: !record.enabled })
    message.success(t('common.statusToggled'))
    fetchRules()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

onMounted(() => {
  fetchRules()
  fetchUnregisteredKeywords()
})
</script>
