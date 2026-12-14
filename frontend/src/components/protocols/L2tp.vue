<template>
  <v-card>
    <v-card-subtitle>L2TP/IPsec</v-card-subtitle>
    <v-card-text>
      <p class="mb-3">
        {{ $t('l2tp.description') }}
      </p>
      <v-row>
        <v-col
          cols="12"
          sm="6"
          md="4"
        >
          <v-text-field
            v-model="data.listen"
            :label="$t('l2tp.listen')"
            :error="!validIPv4(data.listen, true)"
            placeholder="0.0.0.0"
            hide-details
          />
        </v-col>
        <v-col
          cols="12"
          sm="6"
          md="4"
        >
          <v-text-field
            v-model.number="data.listen_port"
            type="number"
            min="1"
            max="65535"
            :error="!validIKEPort(data.listen_port)"
            :label="$t('l2tp.port')"
            hide-details
          />
        </v-col>
        <v-col
          cols="12"
          sm="6"
          md="4"
        >
          <v-text-field
            v-model="data.public_ip"
            :label="$t('l2tp.public')"
            :error="!!data.public_ip && !validIPv4(data.public_ip)"
            placeholder="192.0.2.10"
            hide-details
          />
        </v-col>
      </v-row>
      <v-row>
        <v-col
          cols="12"
          sm="6"
          md="4"
        >
          <v-text-field
            v-model="data.psk"
            :label="$t('l2tp.psk')"
            autocomplete="off"
            hide-details
          >
            <template #append-inner>
              <v-btn
                v-tooltip="$t('l2tp.refresh')"
                :aria-label="$t('l2tp.refresh')"
                icon="mdi-refresh"
                variant="text"
                size="small"
                @click.stop="data.psk = RandomUtil.randomSeq(32)"
              />
            </template>
          </v-text-field>
        </v-col>
        <v-col
          cols="12"
          sm="6"
          md="4"
        >
          <v-text-field
            v-model="data.pool"
            :label="$t('l2tp.pool')"
            :error="!validPrivatePool(data.pool)"
            placeholder="10.20.0.0/24"
            hide-details
          />
        </v-col>
      </v-row>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { Inbound, L2TP } from '@/types/inbounds'
import RandomUtil from '@/plugins/randomUtil'
import { validIPv4, validIKEPort, validPrivatePool } from '@/plugins/l2tpConnection'

const model = defineModel<Inbound>('data', { required: true })
const data = computed(() => model.value as L2TP)
</script>
