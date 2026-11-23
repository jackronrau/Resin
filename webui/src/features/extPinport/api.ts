import { apiRequest } from "../../lib/api-client";
import { createPinportApi } from "./client";

export const pinportApi = createPinportApi(apiRequest);
