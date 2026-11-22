import { apiRequest } from "../../lib/api-client";
import { createIpQualityApi } from "./client";

export const ipQualityApi = createIpQualityApi(apiRequest);
